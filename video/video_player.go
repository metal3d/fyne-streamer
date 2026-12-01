package video

import (
	"context"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"
)

// check that the Player implements the interfaces
var _ fyne.Widget = (*Player)(nil)
var _ desktop.Hoverable = (*Player)(nil)
var _ fyne.Tappable = (*Player)(nil)
var _ fyne.DoubleTappable = (*Player)(nil)

// Player is a Viewer widget with controls and interaction. This widget
// proposes auto-hidden controls, cursor to navigate in the video and,
// and many others features.
type Player struct {
	*Viewer
	autoHideTimer  time.Duration // time to wait before hiding the controls
	autoHide       bool
	cancelAutoHide context.CancelFunc // cancel the autoHide goroutine

	// controlsMu guards controls: the frame callback runs in the pump goroutine
	// while the renderer creates the widget.
	controlsMu sync.Mutex
	controls   *VideoControls
}

// currentControls returns the controls, or nil before the first render.
func (v *Player) currentControls() *VideoControls {
	v.controlsMu.Lock()
	defer v.controlsMu.Unlock()

	return v.controls
}

// NewPlayer returns a new video widget with controls and interaction.
func NewPlayer() *Player {
	v := &Player{
		Viewer:        CreateBaseVideoViewer(),
		autoHideTimer: time.Second * 3,
		autoHide:      true,
	}
	v.ExtendBaseWidget(v)

	// The cursor follows the stream. This is internal: a user callback set with
	// SetOnNewFrame must not replace it. The callback already runs on the main
	// goroutine, so the widget can be touched directly.
	v.frameObserver = func(d time.Duration) {
		if controls := v.currentControls(); controls != nil {
			controls.SetCursorAt(d)
		}
	}

	v.SetOnPreRoll(func() {
		controls := v.currentControls()
		if controls == nil {
			return
		}
		duration, err := v.Duration()
		if err != nil {
			return
		}
		controls.SetDuration(duration)
	})

	return v
}

// CreateRenderer creates a renderer for the video widget.
//
// Implements: fyne.Widget
func (v *Player) CreateRenderer() fyne.WidgetRenderer {
	controls := NewVideoControls(v.Viewer)
	controls.onTapped = func() {
		if !v.autoHide {
			return
		}
		if current := v.currentControls(); current != nil {
			current.Show()
		}
		v.doAutoHide()
	}

	v.controlsMu.Lock()
	v.controls = controls
	v.controlsMu.Unlock()

	// The controls are created after NewPlayer: this is the first moment a
	// timer can be started for them.
	v.doAutoHide()

	return widget.NewSimpleRenderer(
		container.NewStack(
			v.Frame(),
			controls,
		),
	)
}

// DoubleTapped toggles the video widget between playing and paused.
//
// Implements: fyne.DoubleTappable
func (v *Player) DoubleTapped(ev *fyne.PointEvent) {
	if v.Pipeline() == nil {
		return
	}
	// pause video or play
	if v.IsPlaying() {
		v.Pause()
	} else {
		v.Play()
	}
}

// EnableAutoHide sets the autoHide feature of the video widget.
func (v *Player) EnableAutoHide(b bool) {
	v.autoHide = b
	if controls := v.currentControls(); controls != nil {
		controls.Show()
	}
	if b {
		v.doAutoHide()

		return
	}
	if v.cancelAutoHide != nil {
		v.cancelAutoHide()
	}
}

// MouseIn shows the controls of the video widget.
//
// Implements: desktop.Hoverable
func (v *Player) MouseIn(pos *desktop.MouseEvent) {}

// MouseMoved shows the controls of the video widget.
//
// Implements: desktop.Hoverable
func (v *Player) MouseMoved(pos *desktop.MouseEvent) {
	if controls := v.currentControls(); controls != nil {
		controls.Show()
	}
	v.doAutoHide()
}

// MouseOut hides the controls of the video widget.
//
// Implements: desktop.Hoverable
func (v *Player) MouseOut() {}

// SetAutoHideTimer sets the time to wait before hiding the controls.
func (v *Player) SetAutoHideTimer(d time.Duration) {
	v.autoHideTimer = d
}

// Tapped hides the controls of the video widget.
//
// Implements: fyne.Tappable
func (v *Player) Tapped(ev *fyne.PointEvent) {
	controls := v.currentControls()
	if controls == nil || !v.autoHide {
		return
	}
	if controls.Visible() {
		controls.Hide()

		return
	}
	controls.Show()
	v.doAutoHide()
}

// doAutoHide hides the controls after the autoHideTimer duration.
// Each call cancels the previous timer and starts a new one.
func (v *Player) doAutoHide() {
	if !v.autoHide || v.autoHideTimer <= 0 {
		return
	}
	controls := v.currentControls()
	if controls == nil {
		return
	}

	if v.cancelAutoHide != nil {
		v.cancelAutoHide()
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancelAutoHide = cancel

	// Capture the timer before the goroutine starts: reading the field from
	// there would race with SetAutoHideTimer.
	timer := v.autoHideTimer

	go func() {
		select {
		case <-ctx.Done(): // canceled, so do not hide
			return
		case <-time.After(timer):
			// A widget is not goroutine-safe: the update happens on the Fyne
			// main goroutine, like any other UI change.
			runOnUI(controls.Hide)
		}
	}()
}
