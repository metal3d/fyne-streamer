package audio

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"metal3d.org/purego/gst"
)

const (
	// stateTimeout bounds how long a state change is awaited before treating a
	// live stream as asynchronous. Waiting forever in the UI thread is not an
	// option for a microphone or network source.
	stateTimeout = 2 * time.Second

	// busTimeout bounds a bus read, so a watcher notices that its pipeline was
	// released instead of blocking on a message that will never come.
	busTimeout = 100 * time.Millisecond
)

// pipelineHandle returns the current pipeline, or nil when there is none.
func pipelineHandle(mu *sync.Mutex, pipeline **gst.Element) *gst.Element {
	mu.Lock()
	defer mu.Unlock()

	return *pipeline
}

// waitFor waits for a goroutine to stop, and reports whether it did.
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

// runOnUI runs fn on the Fyne main goroutine. Tests and headless programs have
// no application at all, in which case there is no other goroutine to defer to.
func runOnUI(fn func()) {
	if fyne.CurrentApp() == nil {
		fn()

		return
	}
	fyne.Do(fn)
}

// stateName gives the readable name of a GStreamer state for error messages.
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

// checkCodec reports a pipeline parse error with a clearer message when a
// GStreamer plugin is missing, like the video package does.
func checkCodec(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "no element") ||
		strings.Contains(err.Error(), "missing") {
		return fmt.Errorf("missing GStreamer plugin: %w", err)
	}

	return err
}

// quotePipeline quotes a path or URL for GStreamer's pipeline parser.
func quotePipeline(value string) string {
	out := make([]rune, 0, utf8.RuneCountInString(value)+2)
	out = append(out, '"')
	for _, r := range value {
		if r == '"' || r == '\\' {
			out = append(out, '\\')
		}
		out = append(out, r)
	}
	out = append(out, '"')

	return string(out)
}

// logPipelineError reports a GStreamer error without stopping the caller.
func logPipelineError(message string, err error) {
	if err != nil {
		log.Printf("audio: %s: %v", message, err)
	}
}
