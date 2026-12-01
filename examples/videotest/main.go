package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/dialog"
	"github.com/metal3d/fyne-streamer/video"
)

func main() {
	pipeline := `
    videotestsrc name={{ .InputElementName }} ! # the input, a video test
    videoconvert n-threads=4 ! # convert to something usable
    videorate name={{ .VideoRateElementName }} max-rate=30 ! # fix the framerate
    # encode to jpeg (or png), mandatory for appsink
    jpegenc name={{ .ImageEncoderElementName }} quality=80 !
    # the appsink (mandatory)
    appsink name={{ .AppSinkElementName }} drop=true max-lateness=33333 sync=true
    `

	a := app.New()
	w := a.NewWindow("Simple video test")

	videoWidget := video.NewViewer()
	if err := videoWidget.SetPipelineFromString(pipeline); err != nil {
		dialog.ShowError(err, w)
	}
	if err := videoWidget.Play(); err != nil {
		fyne.LogError("cannot play the test stream", err)
	}

	w.Resize(fyne.NewSize(640, 480))
	w.SetContent(videoWidget)
	w.ShowAndRun()
}
