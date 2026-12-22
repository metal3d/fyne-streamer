package audio

import (
	"bytes"
	"fmt"
	"log"
	"strconv"
	"sync"
	"text/template"
	"time"

	"fyne.io/fyne/v2"
	streamer "github.com/metal3d/fyne-streamer"
	"github.com/metal3d/fyne-streamer/internal/utils"
	"metal3d.org/purego/gst"
)

var _ utils.MediaControl = (*Player)(nil)
var _ utils.MediaDuration = (*Player)(nil)
var _ utils.MediaOpener = (*Player)(nil)
var _ utils.MediaSeeker = (*Player)(nil)

// Player plays an audio file or an HTTP(S) stream with GStreamer.
//
// It has no video sink and no appsink: the pipeline ends on the system audio
// output. It is a controller without a visual representation, so the
// application keeps its own play, seek and volume controls.
type Player struct {
	// opMu serializes the public operations that drive the pipeline, so that
	// Clear cannot release it while Play, Seek or SetVolume is using it.
	opMu sync.Mutex

	mu             sync.Mutex
	pipeline       *gst.Element
	watchStop      chan struct{}
	watchDone      chan struct{}
	playing        bool
	duration       time.Duration
	onPreRoll      func()
	onEOS          func()
	onPaused       func()
	onStartPlaying func()
	onTitle        func(string)
	onError        func(error)
}

// NewPlayer creates an audio player with no pipeline yet.
func NewPlayer() *Player {
	utils.GstreamerInit()

	return &Player{}
}

// Pipeline returns the GStreamer pipeline, or nil when no stream is loaded.
// The pipeline belongs to the player; do not release it.
func (p *Player) Pipeline() *gst.Element {
	return pipelineHandle(&p.mu, &p.pipeline)
}

// Open opens a file URI, an HTTP or an HTTPS URL.
func (p *Player) Open(u fyne.URI) error {
	if u == nil {
		return streamer.ErrNoURI
	}

	p.opMu.Lock()
	defer p.opMu.Unlock()

	switch u.Scheme() {
	case "http", "https":
		return p.setPipelineFromStringLocked(fmt.Sprintf(`
    souphttpsrc name={{ .InputElementName }} location=%s !
    decodebin name={{ .DecodeElementName }} use-buffering=true

    {{ .DecodeElementName }}. !
    audioconvert !
    audioresample !
    volume name={{ .VolumeElementName }} !
    autoaudiosink sync=true
    `, quotePipeline(u.String())))
	case "file":
		return p.setPipelineFromStringLocked(fmt.Sprintf(`
    filesrc name={{ .InputElementName }} location=%s !
    decodebin name={{ .DecodeElementName }}

    {{ .DecodeElementName }}. !
    audioconvert !
    audioresample !
    volume name={{ .VolumeElementName }} !
    autoaudiosink sync=true
    `, quotePipeline(u.Path())))
	default:
		return fmt.Errorf("unsupported scheme %q", u.Scheme())
	}
}

// SetPipelineFromString builds and loads a pipeline from a template string.
// It accepts comments starting with # and the ElementMap template names. The
// elements VolumeElementName, InputElementName and DecodeElementName are
// optional: any audio pipeline with a sink works.
func (p *Player) SetPipelineFromString(pipeline string) error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	return p.setPipelineFromStringLocked(pipeline)
}

// setPipelineFromStringLocked is the locked form of SetPipelineFromString.
// opMu must be held.
func (p *Player) setPipelineFromStringLocked(pipeline string) error {
	tpl, err := template.New("pipeline").Option("missingkey=error").Parse(pipeline)
	if err != nil {
		return err
	}
	var buffer bytes.Buffer
	if err := tpl.Execute(&buffer, streamer.ElementMap); err != nil {
		return err
	}

	pipelineObject, err := utils.NewPipelineFromString(buffer.String())
	if err != nil {
		return checkCodec(err)
	}

	return p.setPipelineLocked(pipelineObject)
}

// SetPipeline loads a GStreamer pipeline element directly. The previous
// pipeline, if any, is released.
func (p *Player) SetPipeline(pipeline *gst.Element) error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	return p.setPipelineLocked(pipeline)
}

// setPipelineLocked is the locked form of SetPipeline. opMu must be held.
func (p *Player) setPipelineLocked(pipeline *gst.Element) error {
	if pipeline == nil {
		p.resetLocked()

		return streamer.ErrNoPipeline
	}

	p.resetLocked()

	p.mu.Lock()
	p.pipeline = pipeline
	p.mu.Unlock()

	p.createBus()
	return nil
}

// resetLocked stops the bus watcher and releases the pipeline. opMu must be
// held.
func (p *Player) resetLocked() {
	// The bus belongs to the pipeline: wait for the watcher before releasing
	// the pointer. Its read timeout is short, so this finishes promptly.
	watchDone := p.haltWatch()
	if !waitFor(watchDone) {
		log.Println("audio: the player bus watcher is still running; the pipeline is not released")

		return
	}

	p.mu.Lock()
	pipeline := p.pipeline
	p.pipeline = nil
	p.playing = false
	p.duration = 0
	p.mu.Unlock()

	if pipeline != nil {
		if err := pipeline.SetState(gst.StateNull); err != nil {
			fyne.LogError("audio: failed to stop the player pipeline", err)
		}
		pipeline.Close()
	}
}

// Clear releases the pipeline and stops its goroutines. The player is empty
// afterwards and can load another stream.
func (p *Player) Clear() error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	if p.Pipeline() == nil {
		return streamer.ErrNoPipeline
	}
	p.resetLocked()
	return nil
}

// createBus starts watching the pipeline bus for errors, end of stream and
// tags. It is called with opMu held.
func (p *Player) createBus() {
	pipeline := p.Pipeline()
	if pipeline == nil {
		return
	}
	bus, err := pipeline.GetBus()
	if err != nil {
		fyne.LogError("audio: failed to get the pipeline bus", err)
		return
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	p.mu.Lock()
	p.watchStop = stop
	p.watchDone = done
	p.mu.Unlock()

	go func() {
		defer close(done)
		p.watchBus(bus, stop)
	}()
}

func (p *Player) haltWatch() <-chan struct{} {
	p.mu.Lock()
	stop, done := p.watchStop, p.watchDone
	p.watchStop, p.watchDone = nil, nil
	p.mu.Unlock()

	if stop != nil {
		close(stop)
	}
	return done
}

func (p *Player) watchBus(bus *gst.Bus, stop <-chan struct{}) {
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
				fyne.LogError("audio: failed to read the pipeline bus", err)
			}
			return
		}
		if message == nil {
			continue
		}

		p.handleBusMessage(message)
		message.Close()
	}
}

func (p *Player) handleBusMessage(message *gst.Message) {
	switch message.Type() {
	case gst.MessageError:
		err := message.ParseError()
		fyne.LogError("audio: the pipeline reported an error", err)
		p.mu.Lock()
		p.playing = false
		p.mu.Unlock()
		p.notifyError(err)
	case gst.MessageEOS:
		p.handleEOS()
	case gst.MessageTag:
		title, ok, err := message.ParseTag("title")
		if err != nil {
			fyne.LogError("audio: failed to read the stream tags", err)
			return
		}
		if ok {
			p.notifyTitle(title)
		}
	}
}

// handleEOS pauses the stream, rewinds it to the beginning and notifies the
// callback, so that Play starts over.
func (p *Player) handleEOS() {
	pipeline := p.Pipeline()
	if pipeline != nil {
		if err := pipeline.SetState(gst.StatePaused); err != nil {
			log.Printf("audio: failed to pause at the end of the stream: %v", err)
		}
		_, _, _ = pipeline.GetState(stateTimeout)
		if err := pipeline.SeekSimple(gst.FormatTime, gst.SeekFlagFlush, 0); err != nil {
			log.Printf("audio: failed to rewind the stream: %v", err)
		}
	}

	p.mu.Lock()
	p.playing = false
	p.mu.Unlock()

	p.notifyEOS()
}

// setState moves the pipeline to the requested state and waits for it, with a
// timeout. opMu must be held.
func (p *Player) setState(state gst.State) error {
	pipeline := p.Pipeline()
	if pipeline == nil {
		return streamer.ErrNoPipeline
	}

	if err := pipeline.SetState(state); err != nil {
		return err
	}
	if _, change, err := pipeline.GetState(stateTimeout); err != nil {
		return err
	} else if change == gst.StateChangeFailure {
		return fmt.Errorf("the pipeline cannot reach the %s state", stateName(state))
	}

	p.mu.Lock()
	p.playing = state == gst.StatePlaying
	p.mu.Unlock()

	return nil
}

// Play starts or resumes the stream.
func (p *Player) Play() error {
	p.opMu.Lock()
	err := p.setState(gst.StatePlaying)
	p.opMu.Unlock()
	if err != nil {
		return err
	}

	p.notifyPreRoll()
	p.notifyStartPlaying()
	return nil
}

// Pause pauses the stream without losing its position.
func (p *Player) Pause() error {
	p.opMu.Lock()
	err := p.setState(gst.StatePaused)
	p.opMu.Unlock()
	if err != nil {
		return err
	}

	p.notifyPaused()
	return nil
}

// Stop returns the stream to the null state. The pipeline is kept so Play can
// start it again.
func (p *Player) Stop() error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	return p.setState(gst.StateNull)
}

// IsPlaying reports whether the player is in the playing state.
func (p *Player) IsPlaying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.playing
}

// CurrentPosition returns the position of the stream.
func (p *Player) CurrentPosition() (time.Duration, error) {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	pipeline := p.Pipeline()
	if pipeline == nil {
		return 0, streamer.ErrNoPipeline
	}
	position, err := pipeline.QueryPosition(gst.FormatTime)
	if err != nil {
		return 0, streamer.ErrPositionUnseekable
	}

	return time.Duration(position), nil
}

// Duration returns the duration of the stream if it is known.
func (p *Player) Duration() (time.Duration, error) {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	pipeline := p.Pipeline()
	if pipeline == nil {
		return 0, streamer.ErrNoPipeline
	}

	p.mu.Lock()
	duration := p.duration
	p.mu.Unlock()
	if duration != 0 {
		return duration, nil
	}

	value, err := pipeline.QueryDuration(gst.FormatTime)
	if err != nil {
		return 0, streamer.ErrNoDuration
	}
	duration = time.Duration(value)

	p.mu.Lock()
	p.duration = duration
	p.mu.Unlock()

	return duration, nil
}

// Seek moves the stream to pos. A live stream that cannot be seeked returns
// ErrSeekFailed.
func (p *Player) Seek(pos time.Duration) error {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	pipeline := p.Pipeline()
	if pipeline == nil {
		return streamer.ErrNoPipeline
	}
	if pos < 0 {
		pos = 0
	}
	if err := pipeline.SeekSimple(gst.FormatTime, gst.SeekFlagFlush|gst.SeekFlagAccurate, int64(pos)); err != nil {
		return fmt.Errorf("%w: %v", streamer.ErrSeekFailed, err)
	}

	return nil
}

// SetVolume sets the output volume between 0 and 1. Values outside that range
// are ignored. A pipeline without a VolumeElementName element ignores the
// call.
func (p *Player) SetVolume(volume float64) {
	if volume < 0 || volume > 1 {
		return
	}

	p.opMu.Lock()
	defer p.opMu.Unlock()

	pipeline := p.Pipeline()
	if pipeline == nil {
		return
	}
	element, err := pipeline.GetByName(streamer.VolumeElementName)
	if err != nil {
		return
	}
	defer element.Close()

	if err := element.SetArg("volume", strconv.FormatFloat(volume, 'f', -1, 32)); err != nil {
		fyne.LogError("audio: failed to set the volume", err)
	}
}

// IsMuted reports whether the volume element is muted.
func (p *Player) IsMuted() bool {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	pipeline := p.Pipeline()
	if pipeline == nil {
		return false
	}
	element, err := pipeline.GetByName(streamer.VolumeElementName)
	if err != nil {
		return false
	}
	defer element.Close()

	muted, err := element.GetBool("mute")
	if err != nil {
		fyne.LogError("audio: failed to read the mute property", err)
		return false
	}
	return muted
}

// Mute mutes the audio output.
func (p *Player) Mute() {
	p.setMuted(true)
}

// Unmute unmutes the audio output.
func (p *Player) Unmute() {
	p.setMuted(false)
}

// ToggleMute switches the audio output between muted and unmuted.
func (p *Player) ToggleMute() {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	pipeline := p.Pipeline()
	if pipeline == nil {
		return
	}
	element, err := pipeline.GetByName(streamer.VolumeElementName)
	if err != nil {
		return
	}
	defer element.Close()

	muted, err := element.GetBool("mute")
	if err != nil {
		fyne.LogError("audio: failed to read the mute property", err)
		return
	}
	if err := element.SetArg("mute", strconv.FormatBool(!muted)); err != nil {
		fyne.LogError("audio: failed to set the mute property", err)
	}
}

func (p *Player) setMuted(muted bool) {
	p.opMu.Lock()
	defer p.opMu.Unlock()

	pipeline := p.Pipeline()
	if pipeline == nil {
		return
	}
	element, err := pipeline.GetByName(streamer.VolumeElementName)
	if err != nil {
		return
	}
	defer element.Close()

	if err := element.SetArg("mute", strconv.FormatBool(muted)); err != nil {
		fyne.LogError("audio: failed to set the mute property", err)
	}
}

// SetOnPreRoll sets a callback called when the pipeline has reached its first
// prerolled state, which is when the duration is available.
func (p *Player) SetOnPreRoll(f func()) {
	p.mu.Lock()
	p.onPreRoll = f
	p.mu.Unlock()
}

// SetOnEOS sets a callback called at the end of the stream.
func (p *Player) SetOnEOS(f func()) {
	p.mu.Lock()
	p.onEOS = f
	p.mu.Unlock()
}

// SetOnPaused sets a callback called when the stream is paused.
func (p *Player) SetOnPaused(f func()) {
	p.mu.Lock()
	p.onPaused = f
	p.mu.Unlock()
}

// SetOnStartPlaying sets a callback called when playback starts.
func (p *Player) SetOnStartPlaying(f func()) {
	p.mu.Lock()
	p.onStartPlaying = f
	p.mu.Unlock()
}

// SetOnTitle sets a callback receiving the title tag when the stream has one.
func (p *Player) SetOnTitle(f func(string)) {
	p.mu.Lock()
	p.onTitle = f
	p.mu.Unlock()
}

// SetOnError sets a callback receiving pipeline errors, such as a missing
// GStreamer plugin or an unreadable source.
func (p *Player) SetOnError(f func(error)) {
	p.mu.Lock()
	p.onError = f
	p.mu.Unlock()
}

func (p *Player) notifyPreRoll() {
	p.mu.Lock()
	callback := p.onPreRoll
	p.mu.Unlock()

	if callback != nil {
		runOnUI(callback)
	}
}

func (p *Player) notifyEOS() {
	p.mu.Lock()
	callback := p.onEOS
	p.mu.Unlock()

	if callback != nil {
		runOnUI(callback)
	}
}

func (p *Player) notifyPaused() {
	p.mu.Lock()
	callback := p.onPaused
	p.mu.Unlock()

	if callback != nil {
		runOnUI(callback)
	}
}

func (p *Player) notifyStartPlaying() {
	p.mu.Lock()
	callback := p.onStartPlaying
	p.mu.Unlock()

	if callback != nil {
		runOnUI(callback)
	}
}

func (p *Player) notifyTitle(title string) {
	p.mu.Lock()
	callback := p.onTitle
	p.mu.Unlock()

	if callback != nil {
		runOnUI(func() { callback(title) })
	}
}

func (p *Player) notifyError(err error) {
	p.mu.Lock()
	callback := p.onError
	p.mu.Unlock()

	if callback != nil {
		runOnUI(func() { callback(err) })
	}
}
