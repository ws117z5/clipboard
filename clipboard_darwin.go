//go:build darwin

package clipboard

//#cgo CFLAGS: -x objective-c
//#cgo LDFLAGS: -framework Foundation -framework Cocoa
//#include <Foundation/Foundation.h>
//#include <Cocoa/Cocoa.h>
//unsigned int clipboard_read_string(void **out);
//unsigned int clipboard_read_image(void **out);
//int clipboard_write_string(const void *bytes, NSInteger n);
//int clipboard_write_image(const void *bytes, NSInteger n);
//NSInteger clipboard_change_count();
//int clipboard_content_type();
import "C"
import (
	"context"
	"fmt"
	"os"
	"time"
	"unsafe"

	"github.com/ws117z5/clipboard/log"
)

type _Clipboard struct {
}

func NewClipboard() *_Clipboard {
	return &_Clipboard{}
}

func splitString(str string) []string {
	slices := len(str) / 4000
	res := make([]string, slices)

	for i := 0; i < slices; i++ {
		if i == slices-1 {
			res = append(res, str[i*4000:])
		} else {
			res = append(res, str[i*4000:(i+1)*4000])
		}
	}

	return res

}

// Read returns a chunk of bytes of the clipboard data if it presents
// in the desired format t presents. Otherwise, it returns nil.
func (c *_Clipboard) Read() (*DataFormat, error) {
	lock.Lock()
	defer lock.Unlock()

	typebuf, err := read()
	if err != nil {
		if debug {
			fmt.Fprintf(os.Stderr, "read clipboard err: %v\n", err)
		}
		return &DataFormat{}, err
	}
	return typebuf, nil
}

// Write writes a given buffer to the clipboard in a specified format.
// Write returned a receive-only channel can receive an empty struct
// as a signal, which indicates the clipboard has been overwritten from
// this write.
// If format t indicates an image, then the given buf assumes
// the image data is PNG encoded.
func (c *_Clipboard) Write(data DataFormat) (<-chan struct{}, error) {
	lock.Lock()
	defer lock.Unlock()

	changed, err := write(&data)
	if err != nil {
		if debug {
			fmt.Fprintf(os.Stderr, "write to clipboard err: %v\n", err)
		}
		return nil, err
	}
	return changed, nil
}

// Watch returns a receive-only channel that received the clipboard data
// whenever any change of clipboard data in the desired format happens.
//
// The returned channel will be closed if the given context is canceled.
func (c *_Clipboard) Watch(ctx context.Context) <-chan *DataFormat {
	return watch(ctx)
}

func read() (buf *DataFormat, err error) {
	var (
		data unsafe.Pointer
		n    C.uint
	)

	tp := int(C.clipboard_content_type())

	switch tp {
	case cfText:
		n = C.clipboard_read_string(&data)
	case cfBitmap:
		n = C.clipboard_read_image(&data)
	}
	if data == nil {
		return nil, errUnavailable
	}
	defer C.free(unsafe.Pointer(data))
	if n == 0 {
		return nil, nil
	}
	return &DataFormat{Data: C.GoBytes(data, C.int(n)), Type: int(tp)}, nil
}

func write(data *DataFormat) (<-chan struct{}, error) {
	var ok C.int
	switch data.Type {
	case cfText:
		if len(data.Data.([]byte)) == 0 {
			ok = C.clipboard_write_string(unsafe.Pointer(nil), 0)
		} else {
			ok = C.clipboard_write_string(unsafe.Pointer(&data.Data),
				C.NSInteger(len(data.Data.([]byte))))
		}
	case cfBitmap:
		if len(data.Data.([]byte)) == 0 {
			ok = C.clipboard_write_image(unsafe.Pointer(nil), 0)
		} else {
			ok = C.clipboard_write_image(unsafe.Pointer(&data.Data.([]byte)[0]),
				C.NSInteger(len(data.Data.([]byte))))
		}
	default:
		return nil, errUnsupported
	}
	if ok != 0 {
		return nil, errUnavailable
	}

	// use unbuffered data to prevent goroutine leak
	changed := make(chan struct{}, 1)
	cnt := C.long(C.clipboard_change_count())
	go func() {
		for {
			// not sure if we are too slow or the user too fast :)
			time.Sleep(time.Second)
			cur := C.long(C.clipboard_change_count())
			if cnt != cur {
				changed <- struct{}{}
				close(changed)
				return
			}
		}
	}()
	return changed, nil
}

func watch(ctx context.Context) <-chan *DataFormat {
	recv := make(chan *DataFormat, 1)
	// not sure if we are too slow or the user too fast :)
	ti := time.NewTicker(time.Second)
	lastCount := C.long(C.clipboard_change_count())

	go func() {
		for {
			select {
			case <-ctx.Done():
				close(recv)
				return
			case <-ti.C:
				this := C.long(C.clipboard_change_count())
				if lastCount != this {
					b, err := read()
					if err != nil || b.Data == nil || b.Type == 0 {
						continue
					}
					recv <- b
					lastCount = this
				}
			}
		}
	}()
	return recv
}

func TestRead() {
	// Test if we can read clipboard at all
	clipboard := NewClipboard()
	testData, err := clipboard.Read()
	if err != nil {
		log.Info("Clipboard test read error: " + err.Error())
	} else {
		log.Info("Clipboard test read successful, current content: " + string(testData.Data.([]byte)))
	}
}

func init() {
	log.Info("Initializing clipboard package for darwin")
	TestRead()
}
