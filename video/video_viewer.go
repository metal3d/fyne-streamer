package video

import (
	"fmt"
	"strconv"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/widget"
	streamer "github.com/metal3d/fyne-streamer"
	"github.com/metal3d/fyne-streamer/internal/utils"
	"gitlab.com/metal3d/gst-purego"
)

var _ fyne.Widget = (*Viewer)(nil)
var _ utils.MediaControl = (*Viewer)(nil)
var _ utils.MediaDuration = (*Viewer)(nil)
var _ utils.MediaOpener = (*Viewer)(nil)
var _ utils.MediaSeeker = (*Viewer)(nil)

// Viewer widget is a simple video player with no controls to display.
// This is a base widget to only read a video or that can be extended to create a video player with controls.
//
// The frames are pulled from the GStreamer appsink by a goroutine, decoded and
// pushed to the canvas. The widget never blocks the UI thread on GStreamer: the
// bus is read in its own goroutine too.
type Viewer struct {
	widget.BaseWidget

	// mu guards the pipeline and everything the pump goroutine shares with the
	// UI: a widget method can be called while a frame is being displayed.
	mu             sync.Mutex
	pipeline       *gst.Element
	appSink        *gst.Element
	watchStop      chan struct{}
	watchDone      chan struct{}
	pumpStop       chan struct{}
	pumpDone       chan struct{}
	pumpRunning    bool
	onNewFrame     func(time.Duration)
	onPreRoll      func()
	onEOS          func()
	onPaused       func()
	onStartPlaying func()
	onTitle        func(string)
	// frameObserver is the widget's own frame callback, kept apart from
	// onNewFrame: a Player must keep its cursor in sync even when the user sets
	// a callback of their own.
	frameObserver func(time.Duration)
	width         int
	height        int
	duration      time.Duration

	rate         int
	imageQuality int
	frame        *canvas.Image

	fullscreenWindow fyne.Window
	currentWindow    fyne.Window

	// currentWindowFinder is a function that returns the current window of the
	// widget. It is used to find the current window when the widget is in
	// fullscreen mode.
	// This is necessary because the current widget can be composed in another.
	// Use setCurrentWindowFinder to set this function.
	currentWindowFinder func() fyne.Window

	// originalViewerWidget is the object that is really displayed in the window.
	// This is important to get it for the fullscreen mode.
	originalViewerWidget fyne.CanvasObject
}

// NewViewer creates a new video viewer widget.
func NewViewer() *Viewer {
	v := CreateBaseVideoViewer()
	v.ExtendBaseWidget(v)

	return v
}

// Clear releases the pipeline and every element it holds. The viewer is empty
// afterwards: open another stream or set a new pipeline to use it again.
func (v *Viewer) Clear() error {
	if v.pipelineHandle() == nil {
		return streamer.ErrNoPipeline
	}
	v.reset()

	return nil
}

// CreateRenderer creates a renderer for the video widget.
//
// Implements: fyne.Widget
func (v *Viewer) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(v.frame)
}

// CurrentPosition returns the current position of the stream in time.
func (v *Viewer) CurrentPosition() (time.Duration, error) {
	pipeline := v.pipelineHandle()
	if pipeline == nil {
		return 0, streamer.ErrNoPipeline
	}
	position, err := pipeline.QueryPosition(gst.FormatTime)
	if err != nil {
		return 0, streamer.ErrPositionUnseekable
	}

	return time.Duration(position), nil
}

// Duration returns the duration of the stream if possible.
func (v *Viewer) Duration() (time.Duration, error) {
	pipeline := v.pipelineHandle()
	if pipeline == nil {
		return 0, streamer.ErrNoPipeline
	}

	v.mu.Lock()
	duration := v.duration
	v.mu.Unlock()
	if duration != 0 {
		return duration, nil
	}

	value, err := pipeline.QueryDuration(gst.FormatTime)
	if err != nil {
		return 0, streamer.ErrNoDuration
	}

	duration = time.Duration(value)
	v.mu.Lock()
	v.duration = duration
	v.mu.Unlock()

	return duration, nil
}

// ExtendBaseWidget overrides the ExtendBaseWidget method of the BaseWidget.
// It is used to set the currentWindowFinder function and the object that
// is really displayed in the window (to ensure that fullscreen
// will use the right object).
func (v *Viewer) ExtendBaseWidget(w fyne.Widget) {
	v.BaseWidget.ExtendBaseWidget(w)
	v.setCurrentWindowFinder(w)
	v.originalViewerWidget = w
}

// Frame returns the canvas.Image that is used to display the video.
func (v *Viewer) Frame() *canvas.Image {
	return v.frame
}

// GetBrightness returns the brightness of the video.
func (v *Viewer) GetBrightness() float64 {
	return v.getBalanceProperty("brightness")
}

// GetContrast returns the contrast of the video.
func (v *Viewer) GetContrast() float64 {
	return v.getBalanceProperty("contrast")
}

// GetHue returns the hue of the video.
func (v *Viewer) GetHue() float64 {
	return v.getBalanceProperty("hue")
}

// GetSaturation returns the saturation of the video.
func (v *Viewer) GetSaturation() float64 {
	return v.getBalanceProperty("saturation")
}

// GetVideoBalance returns the contrast, brightness, hue and saturation of the video.
func (v *Viewer) GetVideoBalance() (float64, float64, float64, float64) {
	return v.GetContrast(), v.GetBrightness(), v.GetHue(), v.GetSaturation()
}

// IsMuted returns true if the audio is muted.
func (v *Viewer) IsMuted() bool {
	element, err := v.element(streamer.VolumeElementName)
	if err != nil {
		fyne.LogError("failed to find the volume element", err)

		return false
	}
	defer element.Close()

	muted, err := element.GetBool("mute")
	if err != nil {
		fyne.LogError("failed to read the mute property", err)

		return false
	}

	return muted
}

// IsPlaying returns true if the pipeline is in the playing state.
func (v *Viewer) IsPlaying() bool {
	pipeline := v.pipelineHandle()
	if pipeline == nil {
		return false
	}
	state, _, err := pipeline.GetState(0)

	return err == nil && state == gst.StatePlaying
}

// Mute the audio.
func (v *Viewer) Mute() {
	v.setBoolProperty(streamer.VolumeElementName, "mute", true)
}

// OnStartPlaying sets the function that is called when the playback really
// starts. It is kept for compatibility: prefer SetOnStartPlaying.
func (v *Viewer) OnStartPlaying(f func()) {
	v.SetOnStartPlaying(f)
}

// Pause the stream if the pipeline is not nil.
func (v *Viewer) Pause() error {
	if err := v.setState(gst.StatePaused); err != nil {
		return err
	}
	v.notifyPaused()

	return nil
}

// Pipeline returns the gstreamer pipeline.
func (v *Viewer) Pipeline() *gst.Element {
	return v.pipelineHandle()
}

// Play the stream if the pipeline is not nil.
func (v *Viewer) Play() error {
	if err := v.setState(gst.StatePlaying); err != nil {
		return err
	}

	// The pump exits at the end of the stream: restarting it is what makes a
	// second Play work.
	v.startPump()

	v.mu.Lock()
	callback := v.onStartPlaying
	v.mu.Unlock()
	if callback != nil {
		callback()
	}

	return nil
}

// Seek the position to "pos" Nanoseconds. Set the playing stream to this time position.
// If the element or the pipeline cannot be seekable, the operation is cancelled.
func (v *Viewer) Seek(pos time.Duration) error {
	pipeline := v.pipelineHandle()
	if pipeline == nil {
		return streamer.ErrNoPipeline
	}
	if pos < 0 {
		pos = 0
	}

	// A flushing seek drops what is already queued: without it, the frames of
	// the old position would still be displayed for a moment.
	err := pipeline.SeekSimple(gst.FormatTime, gst.SeekFlagFlush|gst.SeekFlagAccurate, int64(pos))
	if err != nil {
		return fmt.Errorf("%w: %v", streamer.ErrSeekFailed, err)
	}

	return nil
}

// SetBrightness sets the brightness of the video.
func (v *Viewer) SetBrightness(brightness float64) {
	if brightness < -1 || brightness > 1 {
		return
	}
	v.setBalanceProperty("brightness", brightness)
}

// SetContrast sets the contrast of the video.
func (v *Viewer) SetContrast(contrast float64) {
	if contrast < 0 || contrast > 2 {
		return
	}
	v.setBalanceProperty("contrast", contrast)
}

// SetFillMode sets the fill mode of the image.
func (v *Viewer) SetFillMode(mode canvas.ImageFill) {
	v.frame.FillMode = mode
	v.frame.Refresh()
}

// SetFullScreen sets the video widget to fullscreen mode or not.
func (v *Viewer) SetFullScreen(state bool) {
	if state {
		v.fullscreenOn()

		return
	}
	v.fullscreenOff()
}

// SetHue sets the hue of the video.
func (v *Viewer) SetHue(hue float64) {
	if hue < -1 || hue > 1 {
		return
	}
	v.setBalanceProperty("hue", hue)
}

// SetMaxRate sets the max-rate property of the videorate element, and the
// max-lateness of the appsink to the matching frame interval.
// Note that if the rate value is too high, the Video element will fix it automatically.
func (v *Viewer) SetMaxRate(rate int) error {
	if rate <= 0 {
		return fmt.Errorf("the rate should be greater than 0, given value %d", rate)
	}

	rateElement, err := v.element(streamer.VideoRateElementName)
	if err != nil {
		return fmt.Errorf("failed to find the video rate element: %w", err)
	}
	defer rateElement.Close()

	// max-rate is a frame rate, in frames per second: it is not the duration of
	// a frame. max-lateness is a duration, in nanoseconds.
	if err := rateElement.SetArg("max-rate", strconv.Itoa(rate)); err != nil {
		return fmt.Errorf("failed to set the max-rate property: %w", err)
	}

	appSink := v.appsinkHandle()
	if appSink != nil {
		interval := time.Second / time.Duration(rate)
		if err := appSink.SetArg("max-lateness", strconv.FormatInt(interval.Nanoseconds(), 10)); err != nil {
			return fmt.Errorf("failed to set the max-lateness property: %w", err)
		}
	}

	v.mu.Lock()
	v.rate = rate
	v.mu.Unlock()

	return nil
}

// SetMinSize sets the minimum size of the video widget.
func (v *Viewer) SetMinSize(size fyne.Size) {
	v.Frame().SetMinSize(size)
}

// SetOnEOS sets the function to call when EOS is reached in the pipeline, e.g.
// when the video ends.
func (v *Viewer) SetOnEOS(f func()) {
	v.mu.Lock()
	v.onEOS = f
	v.mu.Unlock()
}

// SetOnNewFrame sets the function that is called when a new frame is available
// and presented to the view. The position is set as time.Duration to the function.
func (v *Viewer) SetOnNewFrame(f func(time.Duration)) {
	v.mu.Lock()
	v.onNewFrame = f
	v.mu.Unlock()
}

// SetOnPaused sets the function that is called when the pipeline is paused.
func (v *Viewer) SetOnPaused(f func()) {
	v.mu.Lock()
	v.onPaused = f
	v.mu.Unlock()
}

// SetOnPreRoll sets the function that is called when the pipeline is prerolling.
// At this time, you must be able to get the video size and duration.
func (v *Viewer) SetOnPreRoll(f func()) {
	v.mu.Lock()
	v.onPreRoll = f
	v.mu.Unlock()
}

// SetOnStartPlaying sets the function that is called when the playback really
// starts.
func (v *Viewer) SetOnStartPlaying(f func()) {
	v.mu.Lock()
	v.onStartPlaying = f
	v.mu.Unlock()
}

// SetOnTitle sets the function that is called when the stream announces a
// title, which some containers carry in their tags.
func (v *Viewer) SetOnTitle(f func(string)) {
	v.mu.Lock()
	v.onTitle = f
	v.mu.Unlock()
}

// SetQuality of the image encoder. If the quality is not between 0 and 100,
// nothing is done.
//
// The property is not the same for every encoder: jpegenc has "quality",
// pngenc has "compression-level".
func (v *Viewer) SetQuality(q int) error {
	if q < 0 || q > 100 {
		return fmt.Errorf("the quality should be 0 < q < 100, given value %d", q)
	}

	imageEncoder, err := v.element(streamer.ImageEncoderElementName)
	if err != nil {
		return fmt.Errorf("failed to find the image encoder element: %w", err)
	}
	defer imageEncoder.Close()

	factory, err := imageEncoder.FactoryName()
	if err != nil {
		return fmt.Errorf("failed to get the image encoder factory: %w", err)
	}

	switch factory {
	case "jpegenc":
		if err := imageEncoder.SetArg("quality", strconv.Itoa(q)); err != nil {
			return fmt.Errorf("failed to set the quality property: %w", err)
		}
	case "pngenc":
		// compression-level goes from 0 (best quality) to 9 (worst).
		compressionLevel := 9 - (q * 9 / 100)
		if err := imageEncoder.SetArg("compression-level", strconv.Itoa(compressionLevel)); err != nil {
			return fmt.Errorf("failed to set the compression-level property: %w", err)
		}
	default:
		return fmt.Errorf("the image encoder element is not jpegenc or pngenc, it is %s", factory)
	}

	v.mu.Lock()
	v.imageQuality = q
	v.mu.Unlock()

	return nil
}

// SetSaturation sets the saturation of the video.
func (v *Viewer) SetSaturation(saturation float64) {
	if saturation < 0 || saturation > 2 {
		return
	}
	v.setBalanceProperty("saturation", saturation)
}

// SetScaleMode sets the scale mode of the image. It's not recommended to use other
// mode than canvas.ImageScaleFastest because it can be very slow.
func (v *Viewer) SetScaleMode(mode canvas.ImageScale) {
	v.frame.ScaleMode = mode
	v.frame.Refresh()
}

// SetState sets the state of the pipeline to the given state.
func (v *Viewer) SetState(state gst.State) error {
	return v.setState(state)
}

// SetVolume sets the volume of the audio.
func (v *Viewer) SetVolume(volume float64) {
	if volume < 0 || volume > 1 {
		return
	}
	v.setFloatProperty(streamer.VolumeElementName, "volume", volume)
}

// Stop the stream if the pipeline is not nil. The pipeline is kept, so Play can
// start it again.
func (v *Viewer) Stop() error {
	err := v.setState(gst.StateNull)
	waitFor(v.haltPump())
	if err != nil {
		return err
	}

	return nil
}

// ToggleMute mutes or unmutes the audio.
func (v *Viewer) ToggleMute() {
	if v.IsMuted() {
		v.Unmute()

		return
	}
	v.Mute()
}

// Unmute the audio.
func (v *Viewer) Unmute() {
	v.setBoolProperty(streamer.VolumeElementName, "mute", false)
}

// VideoSize returns the size of the video (resolution in pixels).
func (v *Viewer) VideoSize() fyne.Size {
	v.mu.Lock()
	defer v.mu.Unlock()

	return fyne.NewSize(float32(v.width), float32(v.height))
}

// frameRate returns the frame rate used to size the audio and video queues.
func (v *Viewer) frameRate() int {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.rate <= 0 {
		return 30
	}

	return v.rate
}

// CreateBaseVideoViewer returns a new video widget without the base widget.
// It is useful to create various video widgets with the same base.
// It's MANDATORY to use it to create viewers.
func CreateBaseVideoViewer() *Viewer {
	utils.GstreamerInit()
	v := &Viewer{
		frame:        canvas.NewImageFromResource(nil),
		rate:         30,
		imageQuality: 85,
	}

	v.SetFillMode(canvas.ImageFillContain)
	v.SetScaleMode(canvas.ImageScaleFastest)

	return v
}

// getBalanceProperty reads a property of the videobalance element. A missing
// element or property is logged and reported as 0.
func (v *Viewer) getBalanceProperty(name string) float64 {
	value, err := v.getFloatProperty(streamer.VideoBalanceElementName, name)
	if err != nil {
		fyne.LogError("failed to read the "+name+" property", err)

		return 0
	}

	return value
}

func (v *Viewer) setBalanceProperty(name string, value float64) {
	if err := v.setFloatProperty(streamer.VideoBalanceElementName, name, value); err != nil {
		fyne.LogError("failed to set the "+name+" property", err)
	}
}

func (v *Viewer) getFloatProperty(elementName, property string) (float64, error) {
	element, err := v.element(elementName)
	if err != nil {
		return 0, err
	}
	defer element.Close()

	return element.GetFloat(property)
}

func (v *Viewer) setFloatProperty(elementName, property string, value float64) error {
	element, err := v.element(elementName)
	if err != nil {
		return err
	}
	defer element.Close()

	return element.SetArg(property, strconv.FormatFloat(value, 'f', -1, 32))
}

func (v *Viewer) setBoolProperty(elementName, property string, value bool) {
	element, err := v.element(elementName)
	if err != nil {
		fyne.LogError("failed to find the "+elementName+" element", err)

		return
	}
	defer element.Close()

	if err := element.SetArg(property, strconv.FormatBool(value)); err != nil {
		fyne.LogError("failed to set the "+property+" property", err)
	}
}
