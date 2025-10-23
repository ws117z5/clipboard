//go:build windows

package clipboard

import (
	"context"
	"errors"
	"syscall"
	"time"
	"unsafe"

	"github.com/ws117z5/clipboard/log"
)

var (
	user32                     = syscall.NewLazyDLL("user32.dll")
	kernel32                   = syscall.NewLazyDLL("kernel32.dll")
	openClipboard              = user32.NewProc("OpenClipboard")
	closeClipboard             = user32.NewProc("CloseClipboard")
	emptyClipboard             = user32.NewProc("EmptyClipboard")
	getClipboardData           = user32.NewProc("GetClipboardData")
	setClipboardData           = user32.NewProc("SetClipboardData")
	globalAlloc                = kernel32.NewProc("GlobalAlloc")
	globalFree                 = kernel32.NewProc("GlobalFree")
	globalLock                 = kernel32.NewProc("GlobalLock")
	globalUnlock               = kernel32.NewProc("GlobalUnlock")
	getClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
	isClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
)

type _Clipboard struct {
	lastChangeCount uint32
}

func NewClipboard() *_Clipboard {
	return &_Clipboard{}
}

// ClipboardContentType returns 1 for text, 2 for image, 0 for none
func ClipboardContentType() int {
	// Open clipboard to check formats
	ret, _, _ := openClipboard.Call(0)
	if ret == 0 {
		return 0
	}
	defer closeClipboard.Call()

	// Check for text
	r1, _, _ := isClipboardFormatAvailable.Call(uintptr(cfText))
	if r1 != 0 {
		return 1 // text
	}
	// Check for DIB (device-independent bitmap)
	r2, _, _ := isClipboardFormatAvailable.Call(uintptr(cfDib))
	if r2 != 0 {
		return 2 // image
	}
	// Check for Bitmap
	r3, _, _ := isClipboardFormatAvailable.Call(uintptr(cfBitmap))
	if r3 != 0 {
		return 2 // image
	}
	return 0 // none
}

func (c *_Clipboard) Read() (*DataFormat, error) {

	tp := ClipboardContentType()
	ret, _, _ := openClipboard.Call(0)
	if ret == 0 {
		return nil, errors.New("failed to open clipboard")
	}
	defer closeClipboard.Call()

	var handle uintptr

	if tp == cfText {
		handle, _, _ = getClipboardData.Call(cfText)
		if handle == 0 {
			return nil, errors.New("no text data in clipboard")
		}
	} else if tp == cfBitmap || tp == cfDib {

		// Try DIB first (device-independent bitmap)
		handle, _, _ = getClipboardData.Call(cfDib)
		if handle == 0 {
			// Try Bitmap as fallback
			handle, _, _ = getClipboardData.Call(cfBitmap)
			if handle == 0 {
				return nil, errors.New("no image data in clipboard")
			}
		}
	}

	ptr, _, _ := globalLock.Call(handle)
	if ptr == 0 {
		return nil, errors.New("failed to lock clipboard data")
	}
	defer globalUnlock.Call(handle)

	if tp == cfText {
		text := (*byte)(unsafe.Pointer(ptr))
		data := make([]byte, 0)
		for i := 0; ; i++ {
			b := *(*byte)(unsafe.Pointer(uintptr(unsafe.Pointer(text)) + uintptr(i)))
			if b == 0 {
				break
			}
			data = append(data, b)
		}

		return &DataFormat{Data: string(data), Type: cfText}, nil
	} else if tp == cfBitmap || tp == cfDib {
		// For DIB, the size is not directly available, so we estimate a max size (e.g., 10MB)
		// In production, you should parse the DIB header for the real size
		maxSize := 10 * 1024 * 1024 // 10MB
		data := make([]byte, maxSize)
		var i int
		for i = 0; i < maxSize; i++ {
			b := *(*byte)(unsafe.Pointer(ptr + uintptr(i)))
			data[i] = b
			// Heuristic: DIBs often end with a long run of zeros, break if we see a long run
			if i > 100 && b == 0 && data[i-1] == 0 && data[i-2] == 0 && data[i-3] == 0 {
				break
			}
		}
		return &DataFormat{Data: data[:i], Type: tp}, nil
	}

	return &DataFormat{}, errors.New("unsupported clipboard format")
}

func (c *_Clipboard) Write(data DataFormat) (<-chan struct{}, error) {
	ret, _, _ := openClipboard.Call(0)
	if ret == 0 {
		return nil, errors.New("failed to open clipboard")
	}
	defer closeClipboard.Call()

	emptyClipboard.Call()

	if data.Type == FmtText {
		data.Data = []byte(data.Data.(string) + "\x00")
	}

	handle, _, _ := globalAlloc.Call(gmemMoveable, uintptr(len(data.Data.([]byte))))
	if handle == 0 {
		return nil, errors.New("failed to allocate memory")
	}

	ptr, _, _ := globalLock.Call(handle)
	if ptr == 0 {
		globalFree.Call(handle)
		return nil, errors.New("failed to lock memory")
	}

	for i, b := range data.Data.([]byte) {
		*(*byte)(unsafe.Pointer(ptr + uintptr(i))) = b
	}
	globalUnlock.Call(handle)

	ret, _, _ = setClipboardData.Call(cfText, handle)
	if ret == 0 {
		globalFree.Call(handle)
		return nil, errors.New("failed to set clipboard data")
	}

	return nil, nil
}

func (c *_Clipboard) HasChanged() bool {
	ret, _, _ := getClipboardSequenceNumber.Call()
	currentCount := uint32(ret)

	if c.lastChangeCount == 0 {
		c.lastChangeCount = currentCount
		return false
	}

	if currentCount != c.lastChangeCount {
		c.lastChangeCount = currentCount
		return true
	}

	return false
}

func (c *_Clipboard) Watch(ctx context.Context) <-chan *DataFormat {
	ch := make(chan *DataFormat, 10)

	go func() {
		defer close(ch)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if c.HasChanged() {
					stream, err := c.Read()
					if err == nil && len(stream.Data.([]byte)) > 0 {
						select {
						case ch <- stream:
						case <-ctx.Done():
							return
						default:
							// Channel full, skip this update
						}
					}

				}
			}
		}
	}()

	return ch
}

func TestRead() error {
	// Test if we can read clipboard at all
	clipboard := NewClipboard()
	testData, err := clipboard.Read()
	if err != nil {
		log.Error("Clipboard test read error: " + err.Error())
		return err
	} else {
		log.Info("Clipboard test read successful, current content: " + testData.Data.(string))
		return nil
	}
}

func init() {
	log.Info("Initializing clipboard package for Windows")
	TestRead()
}
