package audio

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"text/template"
	"time"

	streamer "github.com/metal3d/fyne-streamer"
	"github.com/metal3d/fyne-streamer/internal/utils"
	"metal3d.org/purego/gst"
)

// ErrAlreadyRecording is returned by Recorder.Start when a capture is running.
var ErrAlreadyRecording = errors.New("audio: already recording")

// defaultRecorderPipeline captures the default audio source as mono Opus in an
// Ogg container, which is the format Matrix voice messages expect.
const defaultRecorderPipeline = `
autoaudiosrc name={{ .InputElementName }} !
audioconvert !
audioresample !
audio/x-raw,rate=48000,channels=1 !
opusenc !
oggmux !
filesink name={{ .OutputElementName }} location={{ .OutputLocation }}
`

// Recorder captures an audio source to a file with GStreamer.
//
// Start builds and plays a recording pipeline; Stop sends the end-of-stream
// event so the muxer writes the last page before releasing the pipeline. Clear
// releases the pipeline immediately, which is what a cancelled recording wants.
// The zero value is not usable: use NewRecorder.
type Recorder struct {
	// opMu serializes Start, Stop and Clear.
	opMu sync.Mutex

	mu        sync.Mutex
	pipeline  *gst.Element
	watchStop chan struct{}
	watchDone chan struct{}
	eos       chan struct{}
	template  string
	location  string
	started   time.Time
	recording bool
	onError   func(error)
	onEOS     func()
}

// NewRecorder creates a recorder using the default Opus/Ogg pipeline.
func NewRecorder() *Recorder {
	utils.GstreamerInit()

	return &Recorder{template: defaultRecorderPipeline}
}

// IsRecording reports whether a capture is currently running.
func (r *Recorder) IsRecording() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.recording
}

// Elapsed returns how long the current recording has been running, or zero
// when nothing is recorded.
func (r *Recorder) Elapsed() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.recording || r.started.IsZero() {
		return 0
	}
	return time.Since(r.started)
}

// Location returns the output path of the current recording, or an empty
// string when nothing is recorded.
func (r *Recorder) Location() string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.location
}

// SetPipelineFromString replaces the recording pipeline template. The template
// accepts the same ElementMap names as the video pipelines and two extra
// values: OutputLocation (already quoted for GStreamer) and OutputElementName
// (the name to give the filesink). Start fails if the template is invalid.
func (r *Recorder) SetPipelineFromString(pipeline string) error {
	if _, err := renderRecorderPipeline(pipeline, "/tmp/isotope-recording.ogg"); err != nil {
		return err
	}

	r.opMu.Lock()
	defer r.opMu.Unlock()

	r.mu.Lock()
	r.template = pipeline
	r.mu.Unlock()

	return nil
}

// Start begins recording to location. It returns an error when a capture is
// already running, when the location is empty or when the pipeline cannot be
// built. Errors reported asynchronously by GStreamer (microphone busy, missing
// device) are passed to the callback set with SetOnError.
func (r *Recorder) Start(location string) error {
	r.opMu.Lock()
	defer r.opMu.Unlock()

	if pipelineHandle(&r.mu, &r.pipeline) != nil {
		return ErrAlreadyRecording
	}
	if strings.TrimSpace(location) == "" {
		return errors.New("audio: the recording location cannot be empty")
	}

	r.mu.Lock()
	pipelineTemplate := r.template
	r.mu.Unlock()

	rendered, err := renderRecorderPipeline(pipelineTemplate, location)
	if err != nil {
		return err
	}
	pipeline, err := utils.NewPipelineFromString(rendered)
	if err != nil {
		return checkCodec(err)
	}

	if err := pipeline.SetState(gst.StatePlaying); err != nil {
		_ = pipeline.SetState(gst.StateNull)
		pipeline.Close()
		return err
	}
	if _, change, stateErr := pipeline.GetState(stateTimeout); stateErr != nil || change == gst.StateChangeFailure {
		_ = pipeline.SetState(gst.StateNull)
		pipeline.Close()
		if stateErr != nil {
			return stateErr
		}
		return fmt.Errorf("the recording pipeline cannot reach the playing state")
	}

	eos := make(chan struct{})
	r.mu.Lock()
	r.pipeline = pipeline
	r.location = location
	r.started = time.Now()
	r.recording = true
	r.eos = eos
	r.mu.Unlock()

	r.createBus(pipeline, eos)
	return nil
}

// Stop finalizes the recording. It sends the end-of-stream event and waits
// briefly for the muxer to write the last page, then releases the pipeline.
// The output file stays on disk.
func (r *Recorder) Stop() error {
	r.opMu.Lock()
	defer r.opMu.Unlock()

	err := r.releaseLocked(true)
	if errors.Is(err, streamer.ErrNoPipeline) {
		return nil
	}
	return err
}

// Clear stops the recording immediately without finalizing the container. It
// is what a cancelled recording wants, followed by removing the partial file.
func (r *Recorder) Clear() error {
	r.opMu.Lock()
	defer r.opMu.Unlock()

	return r.releaseLocked(false)
}

// releaseLocked finalizes and releases the running pipeline. opMu must be held.
func (r *Recorder) releaseLocked(finalize bool) error {
	pipeline := pipelineHandle(&r.mu, &r.pipeline)
	if pipeline == nil {
		return streamer.ErrNoPipeline
	}

	var stopErr error
	if finalize {
		r.mu.Lock()
		eos := r.eos
		r.mu.Unlock()

		if err := pipeline.SendEOS(); err != nil {
			stopErr = err
		} else if eos != nil {
			select {
			case <-eos:
			case <-time.After(stateTimeout):
			}
		}
	}

	watchDone := r.haltWatch()
	if !waitFor(watchDone) {
		// The watcher still reads the pipeline bus: releasing the pipeline now
		// would be a use after free, so leak it and report the failure.
		r.mu.Lock()
		r.pipeline = nil
		r.recording = false
		r.eos = nil
		r.location = ""
		r.started = time.Time{}
		r.mu.Unlock()
		return errors.New("audio: the recorder bus watcher did not stop")
	}

	if err := pipeline.SetState(gst.StateNull); err != nil && stopErr == nil {
		stopErr = err
	}
	pipeline.Close()

	r.mu.Lock()
	r.pipeline = nil
	r.recording = false
	r.eos = nil
	r.location = ""
	r.started = time.Time{}
	r.mu.Unlock()

	return stopErr
}

// createBus starts watching the recording pipeline bus. opMu must be held.
func (r *Recorder) createBus(pipeline *gst.Element, eos chan struct{}) {
	bus, err := pipeline.GetBus()
	if err != nil {
		log.Printf("audio: failed to get the recording pipeline bus: %v", err)
		return
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	r.mu.Lock()
	r.watchStop = stop
	r.watchDone = done
	r.mu.Unlock()

	go func() {
		defer close(done)
		r.watchBus(bus, stop, eos)
	}()
}

func (r *Recorder) haltWatch() <-chan struct{} {
	r.mu.Lock()
	stop, done := r.watchStop, r.watchDone
	r.watchStop, r.watchDone = nil, nil
	r.mu.Unlock()

	if stop != nil {
		close(stop)
	}
	return done
}

func (r *Recorder) watchBus(bus *gst.Bus, stop <-chan struct{}, eos chan struct{}) {
	eosSent := false
	for {
		select {
		case <-stop:
			return
		default:
		}

		message, err := bus.TimedPopFiltered(busTimeout, gst.MessageError|gst.MessageEOS)
		if err != nil {
			select {
			case <-stop:
			default:
				log.Printf("audio: failed to read the recording pipeline bus: %v", err)
			}
			return
		}
		if message == nil {
			continue
		}

		switch message.Type() {
		case gst.MessageError:
			parseErr := message.ParseError()
			log.Printf("audio: the recording pipeline reported an error: %v", parseErr)
			r.mu.Lock()
			r.recording = false
			r.mu.Unlock()
			r.notifyError(parseErr)
		case gst.MessageEOS:
			if !eosSent {
				eosSent = true
				close(eos)
			}
			r.mu.Lock()
			r.recording = false
			r.mu.Unlock()
			r.notifyEOS()
		}
		message.Close()
	}
}

// renderRecorderPipeline executes a recording template with the element map
// and the output location.
func renderRecorderPipeline(pipeline, location string) (string, error) {
	tpl, err := template.New("recorder").Option("missingkey=error").Parse(pipeline)
	if err != nil {
		return "", err
	}
	data := make(map[string]string, len(streamer.ElementMap)+2)
	for name, element := range streamer.ElementMap {
		data[name] = element
	}
	data["OutputElementName"] = streamer.OutputElementName
	data["OutputLocation"] = quotePipeline(location)

	var buffer bytes.Buffer
	if err := tpl.Execute(&buffer, data); err != nil {
		return "", err
	}
	return buffer.String(), nil
}

// SetOnError sets the callback invoked when the recording pipeline reports an
// error, such as a busy or missing microphone.
func (r *Recorder) SetOnError(f func(error)) {
	r.mu.Lock()
	r.onError = f
	r.mu.Unlock()
}

// SetOnEOS sets the callback invoked when the recording pipeline reaches the
// end of its stream.
func (r *Recorder) SetOnEOS(f func()) {
	r.mu.Lock()
	r.onEOS = f
	r.mu.Unlock()
}

func (r *Recorder) notifyError(err error) {
	r.mu.Lock()
	callback := r.onError
	r.mu.Unlock()

	if callback != nil {
		runOnUI(func() { callback(err) })
	}
}

func (r *Recorder) notifyEOS() {
	r.mu.Lock()
	callback := r.onEOS
	r.mu.Unlock()

	if callback != nil {
		runOnUI(callback)
	}
}
