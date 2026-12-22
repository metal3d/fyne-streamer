package utils

import (
	"regexp"
	"sync"

	"fyne.io/fyne/v2"
	streamer "github.com/metal3d/fyne-streamer"
	"metal3d.org/purego/gst"
)

var initOnce sync.Once

// GstreamerInit initializes GStreamer if it is not already initialized.
//
// The binding initializes on demand, so this is only useful to fail early: a
// machine without libgstreamer1 reports it here instead of at the first frame.
func GstreamerInit() {
	initOnce.Do(func() {
		if err := gst.Init(); err != nil {
			fyne.LogError("failed to initialize GStreamer", err)
		}
	})
}

// GetWindowForElement returns the window that contains the given element.
func GetWindowForElement(o fyne.CanvasObject) fyne.Window {
	canvas := fyne.CurrentApp().Driver().CanvasForObject(o)
	windows := fyne.CurrentApp().Driver().AllWindows()
	for _, w := range windows {
		if w.Canvas() == canvas {
			return w
		}
	}

	return nil
}

// NewPipelineFromString creates a pipeline from its description, with the
// comments removed.
func NewPipelineFromString(pipeline string) (*gst.Element, error) {
	GstreamerInit()
	if !gst.Available() {
		return nil, streamer.ErrGStreamerMissing
	}

	return gst.ParseLaunch(RemoveComments(pipeline))
}

// RemoveComments removes the "#" comments and the indentation of a pipeline
// description, so that it can be written over several lines.
func RemoveComments(s string) string {
	return unindentAndRemoveEmpty(removeHashComments(s))
}

// hashComment matches a comment, not a '#' inside a token: a location such as
// "file:///tmp/take#1.mp4" keeps its fragment.
var hashComment = regexp.MustCompile(`(?m)(?:^|\s+)#.*$`)

func removeHashComments(s string) string {
	return hashComment.ReplaceAllString(s, "")
}

func unindentAndRemoveEmpty(s string) string {
	return regexp.MustCompile(`(?m)^\s*`).ReplaceAllString(s, "")
}
