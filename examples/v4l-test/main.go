package main

import (
	"fmt"
	"runtime"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	"github.com/metal3d/fyne-streamer/video"
)

// pipelineTemplate is the camera pipeline. The first two placeholders are filled
// with the platform source and the optional filter; the names between braces are
// filled by the widget itself (see ElementMap).
const pipelineTemplate = `
    # source element is v4l2src on linux, avfvideosrc on darwin and ksvideosrc on windows
    %s name=cam !
    videoconvert name=convert !
    videoscale !
    videoflip video-direction=horiz name=direction ! # flip video horizontally
    %s # <- this is where the ripple effect is added
    jpegenc name={{ .ImageEncoderElementName }} !
    appsink name={{ .AppSinkElementName }} sync=true
    `

func main() {
	a := app.New()
	w := a.NewWindow("Camera with Ripple Effect")

	var source string
	switch runtime.GOOS {
	case "linux":
		source = "v4l2src"
	case "darwin":
		source = "avfvideosrc"
	case "windows":
		source = "ksvideosrc"
	default:
		panic("unsupported platform")
	}

	viewer := video.NewViewer()
	ripple := true

	// A pipeline cannot be edited in place: adding an element means building a
	// new description. Toggling the effect rebuilds the whole pipeline, which is
	// what a live source allows.
	apply := func() error {
		filter := ""
		if ripple {
			filter = "rippletv !"
		}
		if err := viewer.SetPipelineFromString(fmt.Sprintf(pipelineTemplate, source, filter)); err != nil {
			return err
		}

		return viewer.Play()
	}

	if err := apply(); err != nil {
		panic(err)
	}

	rippleButton := widget.NewButton("Toggle Ripple", func() {
		ripple = !ripple
		// Rebuilding the pipeline waits for the new one to reach PLAYING, which
		// is a blocking call: keep it out of the UI thread.
		go func() {
			if err := apply(); err != nil {
				fyne.Do(func() {
					dialog.ShowError(err, w)
				})
			}
		}()
	})

	viewer.SetOnTitle(func(title string) {
		w.SetTitle(title)
	})

	w.SetContent(container.NewBorder(nil, rippleButton, nil, nil, viewer))
	w.Resize(fyne.NewSize(640, 480))
	w.ShowAndRun()
}
