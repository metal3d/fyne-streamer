package video

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"github.com/stretchr/testify/assert"
)

// The controls follow a tap: a first tap hides them, a second one shows them
// again. The auto-hide timer is pushed far away so that it cannot change the
// widget behind the test's back.
func TestControlVisibility(t *testing.T) {
	setup(t)

	widget := newPlayer(t)
	widget.SetAutoHideTimer(time.Hour)
	window := test.NewWindow(widget)

	pipeline := `
    videotestsrc name={{.InputElementName}} !
    videoconvert !
    videoscale !
    video/x-raw,width=320,height=240 !
    videorate name={{.VideoRateElementName}} !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }}
    `

	err := widget.SetPipelineFromString(pipeline)
	if err != nil {
		t.Fatal(err)
	}

	window.Resize(fyne.NewSize(800, 600))
	window.Show()

	controls := widget.currentControls()
	assert.NotNil(t, controls, "controls should not be nil")
	assert.True(t, controls.Visible())

	widget.Tapped(&fyne.PointEvent{Position: fyne.NewPos(0, 0)})
	assert.False(t, controls.Visible())

	widget.Tapped(&fyne.PointEvent{Position: fyne.NewPos(0, 0)})
	assert.True(t, controls.Visible())
}

func TestShowVideoControls(t *testing.T) {
	setup(t)

	widget := newPlayer(t)
	widget.SetAutoHideTimer(time.Hour)
	window := test.NewWindow(widget)

	pipeline := `
    videotestsrc name={{.InputElementName}} !
    videoconvert !
    videoscale !
    video/x-raw,width=320,height=240 !
    videorate name={{.VideoRateElementName}} !
    videobalance name={{.VideoBalanceElementName}} !
    jpegenc name={{.ImageEncoderElementName}} !
    appsink name={{ .AppSinkElementName }}
    `

	err := widget.SetPipelineFromString(pipeline)
	if err != nil {
		t.Fatal(err)
	}

	window.Resize(fyne.NewSize(800, 600))
	window.Show()

	assert.Nil(t, window.Canvas().Overlays().Top())

	controls := widget.currentControls()

	// press the controls button, it should show the video balance dialog
	controls.renderer.videoControlsButton.Tapped(&fyne.PointEvent{
		Position: fyne.NewPos(0, 0),
	})

	overlay := window.Canvas().Overlays().Top()
	assert.NotNil(t, overlay)
	assert.True(t, overlay.Visible())
}
