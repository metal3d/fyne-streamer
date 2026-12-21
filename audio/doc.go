/*
Package audio drives GStreamer audio pipelines without a video sink.

Player plays a file or an HTTP(S) stream through GStreamer and exposes the
usual transport controls (Play, Pause, Seek, volume and mute). It is a plain
controller, not a widget: an application draws its own controls and calls the
methods.

	p := audio.NewPlayer()
	err := p.Open(storage.NewFileURI("/path/to/track.ogg"))
	err = p.Play()

Recorder captures the default audio source (microphone) to an Ogg/Opus file.
Stop finalizes the file so the muxer writes its last page; Clear discards the
pipeline immediately.

	r := audio.NewRecorder()
	err := r.Start("/tmp/message.ogg")
	// ... later
	err = r.Stop()

Both types own GStreamer pipelines and must be released: call Clear when they
leave the interface. The callbacks run on the Fyne main goroutine, like the
video package callbacks, and must not block.
*/
package audio
