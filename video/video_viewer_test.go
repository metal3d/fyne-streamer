package video

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/test"
	streamer "github.com/metal3d/fyne-streamer"
	"github.com/stretchr/testify/assert"
	"gitlab.com/metal3d/gst-purego"
)

func TestCreateAViewer(t *testing.T) {
	setup(t)
	viewer := newViewer(t)
	_ = test.WidgetRenderer(viewer)
	pipeline := viewer.Pipeline()
	assert.Nil(t, pipeline)
}

func TestCheckMandatoryElements(t *testing.T) {
	setup(t)
	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	err := video.SetPipelineFromString(`
    videotestsrc ! fakesink`)
	assert.NotNil(t, err)
	assert.Contains(t, logBuffer.String(), "could not find element")
	assert.Nil(t, video.Pipeline(), "a pipeline without an appsink must not be kept")
}

func TestCreateVideo(t *testing.T) {
	setup(t)
	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	err := video.SetPipelineFromString(`
    videotestsrc name={{.InputElementName}} !
    videoconvert !
    videoscale !
    video/x-raw,width=320,height=240 !
    videorate name={{.VideoRateElementName}} !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }}`)
	assert.Nil(t, err)

	// pipeline should not be nil
	pipeline := video.Pipeline()
	assert.NotNil(t, pipeline)

	// state should be Null
	state, _, err := pipeline.GetState(0)
	assert.Nil(t, err)
	assert.Equal(t, gst.StateNull, state)

	assert.Nil(t, video.Play())
	time.Sleep(200 * time.Millisecond)
	state, _, err = pipeline.GetState(0)
	assert.Nil(t, err)
	assert.Equal(t, gst.StatePlaying, state, "pipeline should be playing, but its state is %v", state)
	assert.True(t, video.IsPlaying(), "video should be playing, but it is not")

	// check that the video can be paused
	time.Sleep(1 * time.Second)
	assert.Nil(t, video.Pause())
	state, _, err = pipeline.GetState(0)
	assert.Nil(t, err)
	assert.Equal(t, gst.StatePaused, state)
	assert.False(t, video.IsPlaying())

	// ensure that the widget is 320x240
	assert.Equal(t, float32(320), video.VideoSize().Width)
	assert.Equal(t, float32(240), video.VideoSize().Height)
}

func TestOpeningFile(t *testing.T) {
	setup(t)

	video := newViewer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)

	var preRollReached atomic.Bool
	var newFrameReached atomic.Int32
	var hasEOSReached atomic.Bool

	video.SetOnEOS(func() {
		t.Log("EOS")
		hasEOSReached.Store(true)
		cancel()
	})

	video.SetOnPreRoll(func() {
		preRollReached.Store(true)
	})

	video.SetOnNewFrame(func(at time.Duration) {
		newFrameReached.Add(1)
	})

	_ = test.WidgetRenderer(video)
	err := video.Open(storage.NewFileURI(_testVideoFile))
	assert.Nil(t, err)

	// pipeline should not be nil
	pipeline := video.Pipeline()
	assert.NotNil(t, pipeline)

	// state should be Null
	state, _, err := pipeline.GetState(0)
	assert.Nil(t, err)
	assert.Equal(t, gst.StateNull, state)

	assert.Nil(t, video.Play())
	<-ctx.Done()

	assert.True(t, hasEOSReached.Load())
	assert.True(t, preRollReached.Load())
	assert.True(t, newFrameReached.Load() > 0)
}

// After the end of the stream, Play must start again from the beginning: the
// pump has stopped, and the pipeline was rewound.
func TestReplayAfterEOS(t *testing.T) {
	setup(t)

	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	assert.Nil(t, video.Open(storage.NewFileURI(_testVideoFile)))

	ended := make(chan struct{})
	video.SetOnEOS(func() {
		select {
		case <-ended:
		default:
			close(ended)
		}
	})

	assert.Nil(t, video.Play())

	select {
	case <-ended:
	case <-time.After(15 * time.Second):
		t.Fatal("the stream never ended")
	}

	frames := atomic.Int32{}
	video.SetOnNewFrame(func(time.Duration) {
		frames.Add(1)
	})

	// Give the EOS handler the time to pause and rewind the pipeline, then play
	// again. This is what a user does with the play button.
	time.Sleep(300 * time.Millisecond)
	assert.Nil(t, video.Play())
	time.Sleep(time.Second)

	assert.True(t, frames.Load() > 0, "no frame was displayed after playing again")
}

func TestBalance(t *testing.T) {
	setup(t)
	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	err := video.SetPipelineFromString(`
    videotestsrc name={{.InputElementName}} !
    videoconvert !
    videoscale !
    video/x-raw,width=320,height=240 !
    videorate name={{.VideoRateElementName}} !
    videobalance name={{.VideoBalanceElementName}} !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }}`)
	assert.Nil(t, err)

	assert.Nil(t, video.Play())
	contrast, brightness, hue, saturation := video.GetVideoBalance()
	assert.Equal(t, float64(1), contrast)
	assert.Equal(t, float64(0), brightness)
	assert.Equal(t, float64(0), hue)
	assert.Equal(t, float64(1), saturation)

	video.SetContrast(0)
	assert.Equal(t, float64(0), video.GetContrast())

	video.SetBrightness(1)
	assert.Equal(t, float64(1), video.GetBrightness())

	video.SetHue(1)
	assert.Equal(t, float64(1), video.GetHue())

	video.SetSaturation(0)
	assert.Equal(t, float64(0), video.GetSaturation())
}

func TestVolumeAndMute(t *testing.T) {
	setup(t)
	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	err := video.SetPipelineFromString(`
    videotestsrc name={{.InputElementName}} !
    videoconvert !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }}
    audiotestsrc !
    volume name={{.VolumeElementName}} !
    fakesink`)
	assert.Nil(t, err)

	assert.False(t, video.IsMuted())
	video.Mute()
	assert.True(t, video.IsMuted())
	video.ToggleMute()
	assert.False(t, video.IsMuted())

	// Out of range values are ignored.
	video.SetVolume(2)
	assert.False(t, video.IsMuted())
}

func TestSetMaxRate(t *testing.T) {
	setup(t)
	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	err := video.SetPipelineFromString(`
    videotestsrc name={{.InputElementName}} !
    videoconvert !
    videorate name={{.VideoRateElementName}} !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }}`)
	assert.Nil(t, err)

	assert.Nil(t, video.SetMaxRate(15))
	assert.NotNil(t, video.SetMaxRate(0), "a zero rate must be refused")
}

func TestQuality(t *testing.T) {
	setup(t)
	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	err := video.SetPipelineFromString(`
    videotestsrc name={{.InputElementName}} !
    videoconvert !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }}`)
	assert.Nil(t, err)

	assert.Nil(t, video.SetQuality(50))
	assert.NotNil(t, video.SetQuality(200), "a quality above 100 must be refused")
}

func TestFullScreenMode(t *testing.T) {
	setup(t)
	video := newViewer(t)
	win := test.NewWindow(video)
	win.Resize(fyne.NewSize(320, 240))
	win.Show()

	err := video.SetPipelineFromString(`
    videotestsrc name={{.InputElementName}} !
    videoconvert !
    videoscale !
    video/x-raw,width=320,height=240 !
    videorate name={{.VideoRateElementName}} !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }}`)
	assert.Nil(t, err)
	assert.Nil(t, video.Play())

	video.SetFullScreen(true)
	assert.NotNil(t, video.fullscreenWindow)
	assert.True(t, video.fullscreenWindow.FullScreen())

	video.SetFullScreen(false)
	assert.Nil(t, video.fullscreenWindow)
}

func TestSeek(t *testing.T) {
	setup(t)
	video := newViewer(t)
	_ = test.WidgetRenderer(video)
	err := video.Open(storage.NewFileURI(_testVideoFile))
	assert.Nil(t, err)

	assert.Nil(t, video.Play())

	// wait for the first frame
	started := make(chan struct{})
	var once bool
	video.SetOnNewFrame(func(at time.Duration) {
		if !once {
			once = true
			close(started)
		}
	})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the video never started")
	}

	err = video.Seek(2 * time.Second)
	assert.Nil(t, err, "error while seeking position")

	// A flushed pipeline reports its new position once data flows again.
	deadline := time.Now().Add(2 * time.Second)
	for {
		position, positionErr := video.CurrentPosition()
		if positionErr == nil {
			assert.InDelta(t, float64(2*time.Second), float64(position), float64(time.Second))

			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the position was never reported after the seek: %v", positionErr)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestClear(t *testing.T) {
	setup(t)
	video := newViewer(t)

	assert.ErrorIs(t, video.Clear(), streamer.ErrNoPipeline)

	assert.Nil(t, video.SetPipelineFromString(`
    videotestsrc name={{.InputElementName}} !
    videoconvert !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }}`))
	assert.Nil(t, video.Clear())
	assert.Nil(t, video.Pipeline())
}
