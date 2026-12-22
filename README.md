<div align="center">
    <a href="https://pkg.go.dev/github.com/metal3d/fyne-streamer"><img src="https://pkg.go.dev/badge/github.com/metal3d/fyne-streamer.svg" alt="Go Reference"></a>
    <a href="https://goreportcard.com/report/github.com/metal3d/fyne-streamer"><img src="https://goreportcard.com/badge/github.com/metal3d/fyne-streamer" alt="Go Report"/></a>
</div>

# Gstreamer with Fyne - Audio/Video Widget

Fyne-Streamer offers you a number of widgets that will enable you to display videos or manipulate sound with your applications developed with [Fyne](https://fyne.io).

Fyne-Streamer uses Gstreamer, a cross-platform, high-performance and easy-to-use framework. It offers a large variety of filters, effects, decoders and encoders.

Fyne-Streamer also provides an audio controller and a microphone recorder in the
`audio` package, on top of the same GStreamer runtime.

## Installation

Fyne-Streamer talks to GStreamer through
[gst-purego](https://metal3d.org/purego/gst), which opens the libraries at
run time. **No GStreamer development files are needed**: no headers, no
`.pc` files, no `gstreamer-devel` package. The runtime has to be installed, and
the binding reports a missing library through `gst.Available()` instead of
crashing.

What you need:

- Go 1.25 or later;
- Fyne 2.8 (pulled by `go get`) and its own build prerequisites;
- the GStreamer runtime, plus the plugins your pipelines use.

Fyne itself still compiles C code for its window backend, so the usual Fyne
prerequisites apply: a C toolchain and the GL/X11 headers on Linux, the Xcode
command line tools on macOS, MSYS2 with mingw-w64 on Windows. That is about
Fyne, not about GStreamer.

### Linux

Only the runtime packages are needed:

```sh
# Fedora
sudo dnf install gstreamer1 gstreamer1-plugins-base gstreamer1-plugins-good \
                 gstreamer1-plugins-bad-free

# Debian/Ubuntu
sudo apt install libgstreamer1.0-0 gstreamer1.0-plugins-base \
                 gstreamer1.0-plugins-good gstreamer1.0-plugins-bad
```

The binding looks for `libgstreamer-1.0.so.0`, `libgstapp-1.0.so.0` and
`libgobject-2.0.so.0`, which the runtime packages provide. The unversioned
`.so` symlink of the `-devel` package is only a fallback.

### macOS

```sh
brew install gstreamer
```

The libraries are found in `/opt/homebrew/lib` (Apple silicon) or
`/usr/local/lib` (Intel). The official GStreamer `.pkg`, which installs
`/Library/Frameworks/GStreamer.framework`, is supported too: the binding looks
there as well.

With a Homebrew prefix of your own — or for a `.app` bundle that ships the
framework — the loader needs to know where the libraries are:

```sh
export DYLD_FALLBACK_LIBRARY_PATH=/your/prefix/lib
```

A bundled application must embed the GStreamer libraries and plugins and sign
them; the framework installer explains how, and `dylibbundler` automates it.

### Windows

Install the **runtime** MSVC package (64-bit) from the
[GStreamer download page](https://gstreamer.freedesktop.org/download/), then add
its `bin` directory to `PATH`:

```
C:\gstreamer\1.0\msvc_x86_64\bin
```

The binding looks for `gstreamer-1.0-0.dll`, `gstapp-1.0-0.dll` and
`gobject-2.0-0.dll`. GStreamer finds its plugins relative to
`gstreamer-1.0-0.dll` (`..\lib\gstreamer-1.0`), so keep the installation layout:
if you copy the DLLs somewhere else, set `GST_PLUGIN_PATH` to the plugins
directory.

> **Note** the old go-gst requirement of a specific MingW version is gone: the
> GStreamer side is loaded at run time, and the official MSVC build works.

### Plugins

The widgets only need an `appsink` that receives `jpeg` or `png`. The default
pipelines use `souphttpsrc`, `decodebin`, `videoconvert`, `videoscale`,
`videorate`, `videobalance`, `jpegenc`, `audioconvert`, `audioresample`,
`volume` and `autoaudiosink`: that is `base`, `good`, and `libav`/`ugly` for the
H.264 and MPEG-4 decoders used by most videos. A stream that fails with
"missing a plug-in" names the element in the GStreamer error: install the
package that ships it.

Android uses a single `libgstreamer_android.so` built with the NDK and
packaged in the APK: GStreamer's official Android release only ships static
archives, not shared libraries to download at runtime. See
[docs/android.md](./docs/android.md) for the build script, the plugin
profiles, the APK packaging step and the HTTPS/CA certificate setup.

iOS and macOS mobile packaging are not documented yet.

> If you're comfortable with Android or iOS development, you're welcome to provide us a solution!

## Demo

There is a "complete" demo in `./examples/blender-peertube` directory. Get this repository and type:

```
go run -v ./examples/blender-peertube
```

> There are others examples like a green screen remover, camera viewer with effects, and a simple "videotest". You are pleased to read the sources of these example to understand how the viewer and player work.


This application takes video list from [Peertube channel of Blender](https://video.blender.org/), and proposes to stream the videos in a Player. You can also open a local file, or paste a video URL (and press Enter).

Move the mouse over the video to see the controls. Click to hide them, or wait 3 seconds.

![Blender Peertube](./misc/peertube.png)

## Usage

For the moment, two widgets are available:

- `video.Viewer` which is a "simple" video viewer (with sound).  No control buttons are shown. You can control playback, position, pause, volume, etc. with the corresponding methods.
- `video.Player` is a player with ready-to-use controls. This widget inherits from `video.Viewer` and can therefore be controlled using the same methods + those proposed for the control widget.

Import `github.com/metal3d/fyne-streamer/video` in your project, and use it!

> The `Open()` method takes a `fyne.URI`. You can, at this time, provide file uri, or http(s) uri. Other locations are planned to be managed, but you can create your own pipeline as explained later.

Call `Clear()` when the widget leaves the window: it releases the pipeline and
stops the goroutines that read it. A pipeline that is never released keeps a
file descriptor or a camera open.

Errors reported by GStreamer (a missing plugin, a source that cannot be read)
are logged, and passed to the callback set with `SetOnError`:

```go
player.SetOnError(func(err error) {
	dialog.ShowError(err, win)
})
```

`streamer.GStreamerAvailable()` reports whether the runtime could be loaded,
and pipeline creation returns `streamer.ErrGStreamerMissing` when it could not.
An application can check the runtime before creating a widget and show an
installation hint instead.

The callbacks run on the Fyne main goroutine, so they can update the interface
directly; they must not block.

For example, a simple video viewer:

```go
package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/storage"
	"github.com/metal3d/fyne-streamer/video"
)

func main() {
	a := app.New()
	win := a.NewWindow("A viewer")

	viewer := video.NewViewer()
	viewer.Open(storage.NewFileURI("/path/to/a/video"))
	viewer.Play()

	win.SetContent(viewer)
	win.Resize(fyne.NewSize(800, 600))
	win.ShowAndRun()
}
```


Or use a player:

```go
package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/storage"
	"github.com/metal3d/fyne-streamer/video"
)

func main() {
	a := app.New()
	win := a.NewWindow("A player")

	player := video.NewPlayer()
	player.Open(storage.NewFileURI("/path/to/a/video"))
	player.Play()

	win.SetContent(player)
	win.Resize(fyne.NewSize(800, 600))
	win.ShowAndRun()
}
```

You can provide your own pipeline. The pipeline string allows comments and names from the `ElementMap` constant. The mandatory element is the `appsink` named with `.AppSinkElementName` that **must** receive `png` or `jpeg` encoded images.

For example:

```go
package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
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
	videoWidget.SetPipelineFromString(pipeline)
	videoWidget.Play()

	w.Resize(fyne.NewSize(640, 480))
	w.SetContent(videoWidget)
	w.ShowAndRun()
}
```

![Video Test](./misc/videotest.png)

## Audio

The `audio` package drives audio-only pipelines without a video sink:

```go
player := audio.NewPlayer()
player.SetOnError(func(err error) {
	dialog.ShowError(err, win)
})
err := player.Open(storage.NewFileURI("/path/to/track.ogg"))
err = player.Play()
// Pause(), Seek(d), SetVolume(v), Mute() / ToggleMute(), Clear()
```

`audio.Recorder` captures the default audio source to an Ogg/Opus file. The
default pipeline is Opus mono at 48 kHz, the format Matrix voice messages use:

```go
recorder := audio.NewRecorder()
err := recorder.Start("/tmp/message.ogg")
// ... later
err = recorder.Stop() // sends EOS so the muxer writes the last page

// To cancel a recording:
_ = recorder.Clear()
```

Both types release the GStreamer pipeline with `Clear`; the recorder also has
`SetPipelineFromString` for custom capture pipelines. The template receives the
usual `ElementMap` names plus `OutputLocation` (quoted for GStreamer) and
`OutputElementName` (the filesink name).

## Development

The GStreamer binding is [gst-purego](https://metal3d.org/purego/gst)
v0.2.2 or later, which is the release that brings the player primitives this
widget needs (state, position, duration, seek, properties).

Run the tests and the race detector with:

```
go test ./...
go test -race ./video/...
```

The tests need the GStreamer runtime and the base/good/ugly plugins: they play a
small Ogg file and pull frames from `videotestsrc`. They skip nothing, so a
machine without GStreamer reports it as a failure, not as a silent pass.

## Caution

This widget is in early stage and can have several bugs. You are pleased to provide fixes as Pull Requests, or to fill issues.
