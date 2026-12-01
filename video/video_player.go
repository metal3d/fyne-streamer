package video

import (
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
	autoHideTimer time.Duration // time to wait before hiding the controls
	autoHide      bool
	// autoHideJob is a single timer reused for every mouse movement: creating a
	// goroutine and a context per event is a lot of garbage for a hide delay.
	autoHideJob *time.Timer
	// autoHideStop ends the goroutine that watches the timer.
	autoHideStop     chan struct{}
	autoHideStopOnce sync.Once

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

	v.autoHideJob = time.NewTimer(time.Hour)
	v.autoHideJob.Stop()
	v.autoHideStop = make(chan struct{})
	go v.autoHideLoop()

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

	// The play icon follows the state, and the state changes when Play or Pause
	// returns: without this, pausing would leave a pause icon on screen until
	// the next frame, which never comes.
	refreshControls := func() {
		if controls := v.currentControls(); controls != nil {
			controls.Refresh()
		}
	}
	v.SetOnStartPlaying(refreshControls)
	v.SetOnPaused(refreshControls)

	return v
}

// autoHideLoop hides the controls each time the auto-hide timer fires. It is a
// single goroutine per player, stopped by Clear.
func (v *Player) autoHideLoop() {
	for {
		select {
		case <-v.autoHideStop:
			return
		case <-v.autoHideJob.C:
			if controls := v.currentControls(); controls != nil {
				runOnUI(controls.Hide)
			}
		}
	}
}

// Clear releases the stream and stops the timer goroutine. It is safe to call
// it more than once.
func (v *Player) Clear() error {
	v.autoHideJob.Stop()
	v.autoHideStopOnce.Do(func() {
		close(v.autoHideStop)
	})

	return v.Viewer.Clear()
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

	// Play and Pause wait for the pipeline to reach its state, which can take a
	// moment on a network stream: the UI thread must not wait for it.
	go func() {
		if v.IsPlaying() {
			_ = v.Pause()

			return
		}
		_ = v.Play()
	}()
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
	v.autoHideJob.Stop()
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

// doAutoHide (re)arms the timer that hides the controls. The timer is reused:
// with Go 1.23 and later, Stop followed by Reset cannot deliver a stale tick.
func (v *Player) doAutoHide() {
	if !v.autoHide || v.autoHideTimer <= 0 {
		return
	}
	if v.currentControls() == nil {
		return
	}

	v.autoHideJob.Stop()
	v.autoHideJob.Reset(v.autoHideTimer)
}
