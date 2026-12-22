package audio

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2/storage"
	streamer "github.com/metal3d/fyne-streamer"
	"github.com/metal3d/fyne-streamer/internal/utils"
	"github.com/stretchr/testify/assert"
	"metal3d.org/purego/gst"
)

func setup(t *testing.T) {
	t.Helper()
	utils.GstreamerInit()
}

// writeTestOgg records a short generated tone to an Ogg/Opus file so the
// playback tests do not depend on a sound card.
func writeTestOgg(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "tone.ogg")
	recorder := NewRecorder()
	t.Cleanup(func() { _ = recorder.Clear() })
	assert.Nil(t, recorder.SetPipelineFromString(`
    audiotestsrc num-buffers=100 wave=sine !
    audioconvert !
    audioresample !
    audio/x-raw,rate=48000,channels=1 !
    opusenc !
    oggmux !
    filesink name={{ .OutputElementName }} location={{ .OutputLocation }}`))
	eos := make(chan struct{}, 1)
	recorder.SetOnEOS(func() {
		select {
		case eos <- struct{}{}:
		default:
		}
	})
	assert.Nil(t, recorder.Start(path))
	select {
	case <-eos:
	case <-time.After(5 * time.Second):
		t.Fatal("the test recording did not reach the end of its stream")
	}
	assert.Nil(t, recorder.Stop())

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat recorded file: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("recorded file is empty")
	}

	return path
}

func audioFilePipeline(path string) string {
	return `
    filesrc name={{ .InputElementName }} location="` + path + `" !
    decodebin name={{ .DecodeElementName }} !
    audioconvert !
    audioresample !
    volume name={{ .VolumeElementName }} !
    fakesink sync=true`
}

func TestPlayerOpenRejectsUnknownScheme(t *testing.T) {
	setup(t)
	player := NewPlayer()
	t.Cleanup(func() { _ = player.Clear() })

	uri, err := storage.ParseURI("ftp://example.org/track.ogg")
	assert.Nil(t, err)
	err = player.Open(uri)
	assert.Error(t, err)
	assert.Nil(t, player.Pipeline())
}

func TestPlayerTransportAndVolume(t *testing.T) {
	setup(t)
	path := writeTestOgg(t)

	player := NewPlayer()
	t.Cleanup(func() { _ = player.Clear() })
	assert.Nil(t, player.SetPipelineFromString(audioFilePipeline(path)))

	ended := make(chan struct{}, 1)
	player.SetOnEOS(func() {
		select {
		case ended <- struct{}{}:
		default:
		}
	})

	assert.Nil(t, player.Play())
	assert.True(t, player.IsPlaying())

	// The pipeline prorolls and reports a duration for a file.
	deadline := time.Now().Add(3 * time.Second)
	for {
		duration, err := player.Duration()
		if err == nil && duration > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the player never reported a duration")
		}
		time.Sleep(20 * time.Millisecond)
	}

	assert.Nil(t, player.Pause())
	assert.False(t, player.IsPlaying())
	assert.Nil(t, player.Seek(200*time.Millisecond))
	assert.Nil(t, player.Play())

	player.SetVolume(0.25)
	player.SetVolume(2) // ignored
	assert.False(t, player.IsMuted())
	player.Mute()
	assert.True(t, player.IsMuted())
	player.ToggleMute()
	assert.False(t, player.IsMuted())
	player.Unmute()

	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the player never reached the end of the stream")
	}

	// After EOS the stream is paused and rewound, so Play starts over.
	assert.False(t, player.IsPlaying())
	assert.Nil(t, player.Play())
	assert.True(t, player.IsPlaying())

	assert.Nil(t, player.Clear())
	assert.ErrorIs(t, player.Play(), streamer.ErrNoPipeline)
}

func TestPlayerErrorCallback(t *testing.T) {
	setup(t)
	player := NewPlayer()
	t.Cleanup(func() { _ = player.Clear() })

	reported := make(chan error, 1)
	player.SetOnError(func(err error) {
		select {
		case reported <- err:
		default:
		}
	})

	assert.Nil(t, player.SetPipelineFromString(`
    filesrc location=/nonexistent-audio-for-the-test.ogg !
    decodebin !
    audioconvert !
    audioresample !
    fakesink`))
	_ = player.Play()

	select {
	case err := <-reported:
		assert.NotNil(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the pipeline error was not reported")
	}
}

func TestPlayerMissingPluginIsReported(t *testing.T) {
	setup(t)
	player := NewPlayer()
	t.Cleanup(func() { _ = player.Clear() })

	err := player.SetPipelineFromString(`
    filesrc location=/tmp/whatever.ogg !
    decodebin ! no-such-audio-plugin ! fakesink`)
	assert.Error(t, err)
}

func TestRecorderWritesOggFile(t *testing.T) {
	setup(t)
	path := writeTestOgg(t)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 4 || string(data[:4]) != "OggS" {
		t.Fatalf("recording is not an Ogg stream: first bytes %q", data[:min(len(data), 8)])
	}
}

func TestRecorderLifecycle(t *testing.T) {
	setup(t)

	recorder := NewRecorder()
	t.Cleanup(func() { _ = recorder.Clear() })
	assert.Nil(t, recorder.SetPipelineFromString(`
    audiotestsrc is-live=true wave=sine !
    audioconvert !
    audioresample !
    audio/x-raw,rate=48000,channels=1 !
    opusenc !
    oggmux !
    filesink name={{ .OutputElementName }} location={{ .OutputLocation }}`))

	path := filepath.Join(t.TempDir(), "capture.ogg")
	assert.Nil(t, recorder.Start(path))
	assert.True(t, recorder.IsRecording())
	assert.Equal(t, path, recorder.Location())
	assert.ErrorIs(t, recorder.Start(path), ErrAlreadyRecording)

	time.Sleep(150 * time.Millisecond)
	assert.Greater(t, recorder.Elapsed(), time.Duration(0))

	assert.Nil(t, recorder.Stop())
	assert.False(t, recorder.IsRecording())
	assert.Zero(t, recorder.Elapsed())
	assert.Equal(t, "", recorder.Location())
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("recorded file: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("recorded file is empty")
	}

	// Clearing an already stopped recorder is harmless.
	assert.False(t, recorder.IsRecording())
}

func TestRecorderClearDiscardsPipeline(t *testing.T) {
	setup(t)

	recorder := NewRecorder()
	assert.Nil(t, recorder.SetPipelineFromString(`
    audiotestsrc is-live=true !
    audioconvert !
    audioresample !
    audio/x-raw,rate=48000,channels=1 !
    opusenc !
    oggmux !
    filesink name={{ .OutputElementName }} location={{ .OutputLocation }}`))
	path := filepath.Join(t.TempDir(), "cancelled.ogg")
	assert.Nil(t, recorder.Start(path))
	time.Sleep(100 * time.Millisecond)
	assert.Nil(t, recorder.Clear())
	assert.False(t, recorder.IsRecording())
	assert.ErrorIs(t, recorder.Clear(), streamer.ErrNoPipeline)
}

func TestRecorderDefaultPipelineParses(t *testing.T) {
	setup(t)

	rendered, err := renderRecorderPipeline(defaultRecorderPipeline, "/tmp/isotope voice test.ogg")
	assert.Nil(t, err)
	pipeline, err := utils.NewPipelineFromString(rendered)
	assert.Nil(t, err)
	if pipeline != nil {
		assert.Nil(t, pipeline.SetState(gst.StateNull))
		pipeline.Close()
	}
}

func TestRecorderRejectsEmptyLocationAndInvalidTemplate(t *testing.T) {
	setup(t)

	recorder := NewRecorder()
	assert.Error(t, recorder.Start(""))
	assert.Error(t, recorder.SetPipelineFromString("{{ .MissingValue }}"))
	assert.NoError(t, recorder.SetPipelineFromString(defaultRecorderPipeline))
}

func TestRecorderDefaultLocationQuoting(t *testing.T) {
	rendered, err := renderRecorderPipeline(defaultRecorderPipeline, `/tmp/a "quoted" file.ogg`)
	assert.Nil(t, err)
	assert.Contains(t, rendered, `location="/tmp/a \"quoted\" file.ogg"`)
}

func TestPlayerOpenFileURI(t *testing.T) {
	setup(t)

	// Open builds the default autoaudiosink pipeline; parsing succeeds even
	// when the audio device only answers at play time.
	player := NewPlayer()
	t.Cleanup(func() { _ = player.Clear() })
	path := filepath.Join(t.TempDir(), "does-not-exist.ogg")
	assert.Nil(t, player.Open(storage.NewFileURI(path)))
	assert.NotNil(t, player.Pipeline())
}

func TestPlayerOpenURL(t *testing.T) {
	setup(t)

	player := NewPlayer()
	t.Cleanup(func() { _ = player.Clear() })
	uri, err := storage.ParseURI("https://example.org/track.ogg")
	assert.Nil(t, err)
	assert.Nil(t, player.Open(uri))
	assert.NotNil(t, player.Pipeline())
}
