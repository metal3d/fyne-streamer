package video

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	streamer "github.com/metal3d/fyne-streamer"
	"github.com/metal3d/fyne-streamer/internal/utils"
	"metal3d.org/purego/gst"
)

const (
	// stateTimeout is how long a state change may take before it is considered
	// asynchronous and left alone. A network stream can preroll for longer than
	// that, and waiting for it in the UI thread is not an option.
	stateTimeout = 2 * time.Second

	// busTimeout bounds a bus read, so the watcher notices that the pipeline was
	// released instead of blocking on a message that will never come.
	busTimeout = 100 * time.Millisecond
)

// pipelineHandle returns the current pipeline, or nil when there is none.
func (v *Viewer) pipelineHandle() *gst.Element {
	v.mu.Lock()
	defer v.mu.Unlock()

	return v.pipeline
}

// appsinkHandle returns the appsink of the current pipeline, or nil.
func (v *Viewer) appsinkHandle() *gst.Element {
	v.mu.Lock()
	defer v.mu.Unlock()

	return v.appSink
}

// element returns a named element of the pipeline, with its own reference. The
// caller must close it.
func (v *Viewer) element(name string) (*gst.Element, error) {
	pipeline := v.pipelineHandle()
	if pipeline == nil {
		return nil, streamer.ErrNoPipeline
	}

	return pipeline.GetByName(name)
}

// reset releases the pipeline and everything attached to it. The frame is
// cleared, and the next pipeline starts from a blank state. opMu must be held.
func (v *Viewer) reset() {
	// The bus belongs to the pipeline: the watcher has to be out of it before
	// the pipeline is unreffed. The pump, itself, only returns once the pipeline
	// leaves PLAYING.
	watchDone := v.haltWatch()
	watchStopped := waitFor(watchDone)
	pumpDone := v.haltPump()

	v.mu.Lock()
	pipeline, appSink := v.pipeline, v.appSink
	v.pipeline, v.appSink = nil, nil
	v.width, v.height = 0, 0
	v.duration = 0
	v.playing = false
	v.mu.Unlock()

	if pipeline != nil {
		// Leaving PLAYING before dropping the reference is what lets the
		// elements release the device or the file they hold, and what unblocks
		// a pump waiting for a sample.
		if err := pipeline.SetState(gst.StateNull); err != nil {
			fyne.LogError("failed to stop the pipeline", err)
		}
	}

	// Releasing the pipeline while a goroutine still reads from it would be a
	// use after free. If one does not stop, leak the pipeline instead of
	// crashing: the warning says which one.
	if !watchStopped || !waitFor(pumpDone) {
		log.Println("warning: a GStreamer goroutine is still running; the pipeline is not released")

		return
	}

	if appSink != nil {
		appSink.Close()
	}
	if pipeline != nil {
		pipeline.Close()
	}

	runOnUI(func() {
		v.frame.Image = nil
	})
}

// waitFor waits for a goroutine to stop, and reports whether it did. The channel
// is nil when it was never started. All the goroutines are bounded — PullSample
// returns when the pipeline leaves PLAYING, the bus read has a timeout, and the
// state query has one too — so a timeout here means something is wrong, and the
// caller must not release the memory they still use.
func waitFor(done <-chan struct{}) bool {
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	case <-time.After(2 * stateTimeout):
		return false
	}
}

// registerElements finds the elements the widget drives. Only the appsink is
// mandatory: the others are looked up when needed, and a pipeline that does not
// provide them is perfectly valid.
func (v *Viewer) registerElements() error {
	pipeline := v.pipelineHandle()
	if pipeline == nil {
		return streamer.ErrNoPipeline
	}

	appSink, err := pipeline.GetByName(streamer.AppSinkElementName)
	if err != nil || appSink == nil {
		log.Printf("could not find element %q: %v", streamer.AppSinkElementName, err)

		return fmt.Errorf("%w: %q", streamer.ErrMissingAppSink, streamer.AppSinkElementName)
	}

	v.mu.Lock()
	v.appSink = appSink
	v.mu.Unlock()

	return nil
}

// createBus starts watching the pipeline bus. Tags, errors and the end of the
// stream are read by a goroutine: the widget never blocks on GStreamer.
func (v *Viewer) createBus() {
	pipeline := v.pipelineHandle()
	if pipeline == nil {
		return
	}
	bus, err := pipeline.GetBus()
	if err != nil {
		fyne.LogError("failed to get the pipeline bus", err)

		return
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	v.mu.Lock()
	v.watchStop = stop
	v.watchDone = done
	v.mu.Unlock()

	go func() {
		defer close(done)
		v.watchBus(bus, stop)
	}()
}

// watchBus reads the pipeline bus until the pipeline is released.
func (v *Viewer) watchBus(bus *gst.Bus, stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		default:
		}

		message, err := bus.TimedPopFiltered(busTimeout, gst.MessageError|gst.MessageEOS|gst.MessageTag)
		if err != nil {
			select {
			case <-stop:
			default:
				fyne.LogError("failed to read the pipeline bus", err)
			}

			return
		}
		if message == nil {
			continue
		}
		select {
		case <-stop:
			message.Close()
			return
		default:
		}

		v.handleBusMessage(message)
		message.Close()
	}
}

func (v *Viewer) handleBusMessage(message *gst.Message) {
	switch message.Type() {
	case gst.MessageError:
		err := message.ParseError()
		fyne.LogError("the pipeline reported an error", err)
		v.notifyError(err)
	case gst.MessageEOS:
		v.handleEOS()
	case gst.MessageTag:
		title, ok, err := message.ParseTag("title")
		if err != nil {
			fyne.LogError("failed to read the stream tags", err)

			return
		}
		if ok {
			v.notifyTitle(title)
		}
	}
}

// handleEOS pauses the stream on its last frame and rewinds it, so that Play
// starts over. The pump has already stopped by the time this runs.
func (v *Viewer) handleEOS() {
	pipeline := v.pipelineHandle()
	if pipeline != nil {
		if err := v.setState(gst.StatePaused); err != nil {
			log.Printf("failed to pause the pipeline at the end of the stream: %v", err)
		}
		// A live stream cannot be rewound: that is not an error, the next Play
		// just continues where it is.
		if err := pipeline.SeekSimple(gst.FormatTime, gst.SeekFlagFlush, 0); err != nil {
			log.Printf("failed to rewind the pipeline: %v", err)
		}
	}

	// The callback is notified once the pipeline is paused and rewound: a
	// callback that calls Play (to replay) then starts from the beginning
	// instead of racing the two operations.
	v.notifyEOS()
}

// setState moves the pipeline to the requested state and waits for it, with a
// timeout. GStreamer changes state asynchronously: returning as soon as the
// request was accepted makes the widget lie about its own state.
func (v *Viewer) setState(state gst.State) error {
	pipeline := v.pipelineHandle()
	if pipeline == nil {
		return streamer.ErrNoPipeline
	}

	if err := pipeline.SetState(state); err != nil {
		return err
	}

	_, change, err := pipeline.GetState(stateTimeout)
	if err != nil {
		return err
	}
	if change == gst.StateChangeFailure {
		return fmt.Errorf("the pipeline cannot reach the %s state", stateName(state))
	}

	v.mu.Lock()
	v.playing = state == gst.StatePlaying
	v.mu.Unlock()

	return nil
}

func stateName(state gst.State) string {
	switch state {
	case gst.StateNull:
		return "null"
	case gst.StateReady:
		return "ready"
	case gst.StatePaused:
		return "paused"
	case gst.StatePlaying:
		return "playing"
	default:
		return "unknown"
	}
}

// startPump starts the goroutine that turns appsink samples into frames, unless
// one is already running.
func (v *Viewer) startPump() {
	v.mu.Lock()
	pipeline, appSink := v.pipeline, v.appSink
	if v.pumpRunning || pipeline == nil || appSink == nil {
		v.mu.Unlock()

		return
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	v.pumpStop = stop
	v.pumpDone = done
	v.pumpRunning = true
	v.mu.Unlock()

	go func() {
		defer func() {
			v.mu.Lock()
			if v.pumpStop == stop {
				v.pumpStop = nil
				v.pumpDone = nil
				v.pumpRunning = false
			}
			v.mu.Unlock()
			close(done)
		}()
		v.pump(pipeline, appSink, stop)
	}()
}

// haltPump stops the frame pump and returns a channel closed once it has really
// stopped. A pump blocked in PullSample only returns once the pipeline leaves
// PLAYING, so the caller must change the state before waiting on it.
func (v *Viewer) haltPump() <-chan struct{} {
	v.mu.Lock()
	stop, done := v.pumpStop, v.pumpDone
	v.pumpStop, v.pumpDone = nil, nil
	v.pumpRunning = false
	v.mu.Unlock()

	if stop != nil {
		close(stop)
	}

	return done
}

// haltWatch stops the bus watcher and returns a channel closed once it has
// really stopped.
func (v *Viewer) haltWatch() <-chan struct{} {
	v.mu.Lock()
	stop, done := v.watchStop, v.watchDone
	v.watchStop, v.watchDone = nil, nil
	v.mu.Unlock()

	if stop != nil {
		close(stop)
	}

	return done
}

// pump pulls the samples out of the appsink and displays them. It is the only
// goroutine reading the sink, and it stops on the first nil sample: the stream
// ended or the pipeline left PLAYING.
func (v *Viewer) pump(pipeline, appSink *gst.Element, stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		default:
		}

		sample, err := appSink.PullSample()
		if err != nil {
			select {
			case <-stop:
			default:
				fyne.LogError("failed to pull a sample from the appsink", err)
			}

			return
		}
		if sample == nil {
			return
		}

		frame := sample.Bytes()
		sample.Close()

		if !v.displayFrame(frame) {
			continue
		}
		if position, err := pipeline.QueryPosition(gst.FormatTime); err == nil {
			v.notifyNewFrame(time.Duration(position))
		}
	}
}

// displayFrame decodes an encoded frame and puts it in the canvas image. It
// reports whether the frame could be displayed.
func (v *Viewer) displayFrame(frame []byte) bool {
	img, _, err := image.Decode(bytes.NewReader(frame))
	if err != nil {
		fyne.LogError("failed to decode a video frame", err)

		return false
	}

	bounds := img.Bounds()
	first := v.setVideoSize(bounds.Dx(), bounds.Dy())

	// Only one update is queued on the UI at a time, and it displays the latest
	// frame: a rendering session that cannot keep up drops frames instead of
	// piling decoded images up in memory.
	v.pendingFrame.Store(&img)
	if v.frameQueued.CompareAndSwap(false, true) {
		runOnUI(func() {
			pending := v.pendingFrame.Swap(nil)
			v.frameQueued.Store(false)
			if pending == nil {
				return
			}
			v.frame.Image = *pending
			v.frame.Refresh()
		})
	}

	if first {
		v.readDuration()
		v.notifyPreRoll()
	}

	return true
}

// runOnUI runs fn on the Fyne main goroutine. Tests and headless programs have
// no application at all, in which case there is no other goroutine to defer to.
func runOnUI(fn func()) {
	if fyne.CurrentApp() == nil {
		fn()

		return
	}
	fyne.Do(fn)
}

// readDuration caches the duration of the stream. It is only available once the
// pipeline has prerolled, which is why it is read with the first frame.
func (v *Viewer) readDuration() {
	pipeline := v.pipelineHandle()
	if pipeline == nil {
		return
	}
	duration, err := pipeline.QueryDuration(gst.FormatTime)
	if err != nil {
		return
	}

	v.mu.Lock()
	v.duration = time.Duration(duration)
	v.mu.Unlock()
}

func (v *Viewer) setVideoSize(width, height int) bool {
	v.mu.Lock()
	defer v.mu.Unlock()

	changed := v.width != width || v.height != height
	v.width, v.height = width, height

	return changed
}

// The callbacks below run on the Fyne main goroutine: a user updating the title
// of the window, or a label, does not have to wrap the code in fyne.Do. They are
// called from the goroutines that read the bus or pull the frames, which is why
// they are dispatched rather than called in place.

func (v *Viewer) notifyNewFrame(position time.Duration) {
	v.mu.Lock()
	observer, callback := v.frameObserver, v.onNewFrame
	v.mu.Unlock()

	runOnUI(func() {
		if observer != nil {
			observer(position)
		}
		if callback != nil {
			callback(position)
		}
	})
}

func (v *Viewer) notifyPreRoll() {
	v.mu.Lock()
	callback := v.onPreRoll
	v.mu.Unlock()

	if callback != nil {
		runOnUI(callback)
	}
}

func (v *Viewer) notifyPaused() {
	v.mu.Lock()
	callback := v.onPaused
	v.mu.Unlock()

	if callback != nil {
		runOnUI(callback)
	}
}

func (v *Viewer) notifyEOS() {
	v.mu.Lock()
	callback := v.onEOS
	v.mu.Unlock()

	if callback != nil {
		runOnUI(callback)
	}
}

func (v *Viewer) notifyTitle(title string) {
	v.mu.Lock()
	callback := v.onTitle
	v.mu.Unlock()

	if callback != nil {
		runOnUI(func() {
			callback(title)
		})
	}
}

func (v *Viewer) notifyError(err error) {
	v.mu.Lock()
	callback := v.onError
	v.mu.Unlock()

	if callback != nil {
		runOnUI(func() {
			callback(err)
		})
	}
}

func (v *Viewer) notifyStartPlaying() {
	v.mu.Lock()
	callback := v.onStartPlaying
	v.mu.Unlock()

	if callback != nil {
		runOnUI(callback)
	}
}

func (v *Viewer) setCurrentWindowFinder(w fyne.CanvasObject) {
	v.currentWindowFinder = func() fyne.Window {
		return utils.GetWindowForElement(w)
	}
}

// fullscreenOff closes the fullscreen window and lets the handler registered in
// fullscreenOn show the original window again.
func (v *Viewer) fullscreenOff() {
	window := v.fullscreenWindow
	if window == nil {
		fyne.LogError("could not find the fullscreen window", nil)

		return
	}
	v.fullscreenWindow = nil
	window.Close()
}

// fullscreenOn shows the video widget in a dedicated fullscreen window, with the
// original window hidden underneath.
func (v *Viewer) fullscreenOn() {
	if v.currentWindow == nil {
		v.currentWindow = v.currentWindowFinder()
		if v.currentWindow == nil {
			fyne.LogError("could not find current window", nil)

			return
		}
	}

	fsWindow := fyne.CurrentApp().NewWindow("")
	v.fullscreenWindow = fsWindow

	// ESC or F leaves fullscreen, as in most players.
	fsWindow.Canvas().SetOnTypedKey(func(k *fyne.KeyEvent) {
		if k.Name == fyne.KeyEscape || k.Name == fyne.KeyF {
			v.fullscreenOff()
		}
	})

	if v.originalViewerWidget == nil {
		v.originalViewerWidget = v
	}

	fsWindow.SetContent(container.NewStack(
		canvas.NewRectangle(color.Black),
		v.originalViewerWidget,
	))

	fsWindow.SetOnClosed(func() {
		v.fullscreenWindow = nil
		v.currentWindow.Show()
		v.currentWindow.Content().Refresh()
	})

	v.currentWindow.Hide()
	fsWindow.SetFullScreen(true)
	fsWindow.SetPadded(false)
	fsWindow.Show()
}
