package video

import (
	"bytes"
	"log"
	"os"
	"sync"
	"testing"

	"github.com/metal3d/fyne-streamer/internal/utils"
)

const (
	_testVideoFile = "./test-files/testvideo.ogv"
)

// syncBuffer is a log destination that the widget goroutines can write to while
// the test reads it: the bus watcher logs from its own goroutine.
type syncBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buffer.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buffer.String()
}

func (b *syncBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.buffer.Reset()
}

var logBuffer syncBuffer

// setup redirects the log for the duration of the test.
func setup(t *testing.T) {
	utils.GstreamerInit()
	log.SetOutput(&logBuffer)
	t.Cleanup(func() {
		logBuffer.Reset()
		log.SetOutput(os.Stderr)
	})
}

// newViewer returns a viewer that is released at the end of the test. Without
// it, the bus watcher and the frame pump outlive the test and keep logging into
// the next one.
func newViewer(t *testing.T) *Viewer {
	t.Helper()

	viewer := NewViewer()
	t.Cleanup(func() {
		_ = viewer.Clear()
	})

	return viewer
}

// newPlayer returns a player that is released at the end of the test.
func newPlayer(t *testing.T) *Player {
	t.Helper()

	player := NewPlayer()
	t.Cleanup(func() {
		_ = player.Clear()
	})

	return player
}
