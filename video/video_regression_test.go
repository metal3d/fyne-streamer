package video

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	streamer "github.com/metal3d/fyne-streamer"
	"github.com/stretchr/testify/assert"
	"gitlab.com/metal3d/gst-purego"
)

const (
	_ballPipeline = `
    videotestsrc name={{.InputElementName}} pattern=ball background-color=0x00FF00 !
    videoconvert !
    videorate name={{.VideoRateElementName}} !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }} sync=true
    `

	_smptePipeline = `
    videotestsrc name={{.InputElementName}} pattern=smpte !
    videoconvert !
    videorate name={{.VideoRateElementName}} !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }} sync=true
    `
)

// waitForFrame waits for the next displayed frame. The callback runs on the
// Fyne goroutine (inline in the test driver) and only signals: the test never
// reads widget state from another goroutine.
func waitForFrame(t *testing.T, viewer *Viewer, timeout time.Duration) {
	t.Helper()

	frames := make(chan struct{}, 1)
	viewer.SetOnNewFrame(func(time.Duration) {
		select {
		case frames <- struct{}{}:
		default:
		}
	})
	select {
	case <-frames:
	case <-time.After(timeout):
		t.Fatal("no frame was displayed")
	}
}

func TestOpenNil(t *testing.T) {
	setup(t)

	video := newViewer(t)
	assert.ErrorIs(t, video.Open(nil), streamer.ErrNoURI)
}

// SetState is public: asking for PLAYING must start the frame pump, or the
// widget would show a frozen image.
func TestSetStateStartsThePump(t *testing.T) {
	setup(t)

	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	assert.Nil(t, video.SetPipelineFromString(_ballPipeline))
	assert.Nil(t, video.SetState(gst.StatePlaying))

	waitForFrame(t, video, 5*time.Second)
	assert.True(t, video.IsPlaying())
}

// Replacing a pipeline while it plays used to leave the pump and the bus
// watcher on a pipeline that reset released.
func TestReplacePipelineWhilePlaying(t *testing.T) {
	setup(t)

	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	assert.Nil(t, video.SetPipelineFromString(_ballPipeline))
	assert.Nil(t, video.Play())
	waitForFrame(t, video, 5*time.Second)

	assert.Nil(t, video.SetPipelineFromString(_smptePipeline))
	assert.Nil(t, video.Play())
	waitForFrame(t, video, 5*time.Second)

	assert.NotNil(t, video.Pipeline())
	assert.True(t, video.IsPlaying())
}

func TestClearWhilePlaying(t *testing.T) {
	setup(t)

	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	assert.Nil(t, video.SetPipelineFromString(_ballPipeline))
	assert.Nil(t, video.Play())
	waitForFrame(t, video, 5*time.Second)

	assert.Nil(t, video.Clear())
	assert.Nil(t, video.Pipeline())
	assert.ErrorIs(t, video.Play(), streamer.ErrNoPipeline)
}

// Pausing changes the state, and nothing refreshes the controls afterwards: the
// play icon has to follow without waiting for a frame that will never come.
func TestPauseUpdatesThePlayIcon(t *testing.T) {
	setup(t)

	player := newPlayer(t)
	player.SetAutoHideTimer(time.Hour)
	window := test.NewWindow(player)
	window.Resize(fyne.NewSize(320, 240))
	window.Show()

	assert.Nil(t, player.SetPipelineFromString(_ballPipeline))
	assert.Nil(t, player.Play())
	waitForFrame(t, player.Viewer, 5*time.Second)

	controls := player.currentControls()
	assert.NotNil(t, controls)

	assert.Nil(t, player.Pause())
	assert.Equal(t, theme.MediaPlayIcon().Name(), controls.renderer.playbutton.Icon.Name(),
		"a paused stream shows the play icon")

	assert.Nil(t, player.Play())
	assert.Equal(t, theme.MediaPauseIcon().Name(), controls.renderer.playbutton.Icon.Name(),
		"a playing stream shows the pause icon")
}

// A pipeline that cannot open its source reports the failure on the bus, and
// the widget has to be able to pass it to the application.
func TestOnError(t *testing.T) {
	setup(t)

	video := newViewer(t)
	_ = test.WidgetRenderer(video)

	reported := make(chan error, 1)
	video.SetOnError(func(err error) {
		select {
		case reported <- err:
		default:
		}
	})

	err := video.SetPipelineFromString(`
    filesrc location=/nonexistent-video-for-the-test.mp4 !
    decodebin !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }}`)
	assert.Nil(t, err)

	// Play waits for a state that will never be reached, and fails; the bus
	// error is what the callback is for.
	_ = video.Play()

	select {
	case err := <-reported:
		assert.NotNil(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the pipeline error was not reported")
	}
}

// Stop keeps the pipeline so that Play can start it again.
func TestStopThenPlay(t *testing.T) {
	setup(t)

	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	assert.Nil(t, video.SetPipelineFromString(_ballPipeline))
	assert.Nil(t, video.Play())
	waitForFrame(t, video, 5*time.Second)

	assert.Nil(t, video.Stop())
	assert.False(t, video.IsPlaying())

	assert.Nil(t, video.Play())
	waitForFrame(t, video, 5*time.Second)
	assert.True(t, video.IsPlaying())
}

// A file that does not exist must fail through the normal error path, not with
// a panic.
func TestOpenMissingFile(t *testing.T) {
	setup(t)

	video := newViewer(t)
	_ = test.WidgetRenderer(video)

	err := video.Open(storage.NewFileURI("/nonexistent-video-for-the-test.mp4"))
	assert.Nil(t, err, "the pipeline is built, the failure comes from GStreamer")
}
