package clipboard

import (
	"context"
	"errors"
	"sync"
)

// DataFormat represents clipboard data in a specific format.

var (
	// activate only for running tests.
	debug          = false
	errUnavailable = errors.New("clipboard unavailable")
	errUnsupported = errors.New("unsupported format")
)

const (
	FmtText  = 1
	FmtImage = 2
)

const (
	cfText       = 1
	cfBitmap     = 2
	cfDib        = 8
	gmemMoveable = 0x0002
)

var (
	// Due to the limitation on operating systems (such as darwin),
	// concurrent read can even cause panic, use a global lock to
	// guarantee one read at a time.
	lock      = sync.Mutex{}
	initOnce  sync.Once
	initError error
)

type Clipboard interface {
	Watch(ctx context.Context) <-chan *DataFormat
	Read() (*DataFormat, error)
	Write(DataFormat) (<-chan struct{}, error)
}

type DataFormat struct {
	Type int
	Data interface{}
}

var clipboardInstance Clipboard

func GetClipboardInstance() Clipboard {
	if clipboardInstance == nil {
		initOnce.Do(func() {
			clipboardInstance = NewClipboard() //nolint
		})
	}
	return clipboardInstance
}

func (d *DataFormat) TypeString() string {
	if d.Type == FmtText {
		return "text"
	}
	if d.Type == FmtImage {
		return "image"
	}
	return "unknown"
}

func (d *DataFormat) Len() int {
	if d.Type == FmtText {
		return len(d.Data.(string))
	}
	if d.Type == FmtImage {
		return len(d.Data.([]byte))
	}
	return 0
}
