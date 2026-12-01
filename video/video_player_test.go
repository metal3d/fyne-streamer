package video

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/test"
	"github.com/metal3d/fyne-streamer/internal/utils"
	"github.com/stretchr/testify/assert"
)

func init() {
	utils.GstreamerInit()
}

func TestCreatePlayer(t *testing.T) {
	setup(t)
	player := newPlayer(t)
	_ = test.WidgetRenderer(player)
	pipeline := player.Pipeline()
	assert.Nil(t, pipeline)
}

func TestPlayerCursor(t *testing.T) {
	setup(t)
	player := newPlayer(t)
	window := test.NewWindow(player)
	window.Resize(fyne.NewSize(320, 240))
	window.Show()

	err := player.Open(storage.NewFileURI(_testVideoFile))
	assert.Nil(t, err)

	err = player.Play()
	assert.Nil(t, err)

	// The cursor is written from the frame callback, in the pump goroutine.
	// Reading it from there keeps the test free of a data race on widget state.
	seen := make(chan struct{})
	var once sync.Once
	var position atomic.Int64
	player.SetOnNewFrame(func(d time.Duration) {
		position.Store(int64(d))
		if d < 50*time.Millisecond {
			// The first frames of a stream are at (almost) position zero.
			return
		}
		once.Do(func() {
			assert.Greater(t, player.controls.renderer.cursor.Value, float64(0),
				"the cursor should have moved")
			assert.Greater(t, player.controls.renderer.cursor.Max, float64(0),
				"the duration should have been set")

			close(seen)
		})
	})

	select {
	case <-seen:
	case <-time.After(5 * time.Second):
		t.Fatal("no frame was displayed")
	}
	assert.Greater(t, position.Load(), int64(0), "the frame position should advance")
}
