<div align="center">
    <a href="https://pkg.go.dev/github.com/metal3d/fyne-streamer"><img src="https://pkg.go.dev/badge/github.com/metal3d/fyne-streamer.svg" alt="Go Reference"></a>
    <a href="https://goreportcard.com/report/github.com/metal3d/fyne-streamer"><img src="https://goreportcard.com/badge/github.com/metal3d/fyne-streamer" alt="Go Report"/></a>
</div>

# Gstreamer with Fyne - Audio/Video Widget

Fyne-Streamer offers you a number of widgets that will enable you to display videos or manipulate sound with your applications developed with [Fyne](https://fyne.io).

Fyne-Streamer uses Gstreamer, a cross-platform, high-performance and easy-to-use framework. It offers a large variety of filters, effects, decoders and encoders.

For the moment, Fyne-Streamer doesn't provide an Audio widget (but it will soon), although the video widget plays video sound correctly.

## Installation

Fyne-Streamer is built on [gst-purego](https://gitlab.com/metal3d/gst-purego), a
cgo-free binding for GStreamer loaded at run time. **The GStreamer development
files (`gstreamer-devel`, headers, `.pc` files) are not needed anymore**: only the
runtime libraries have to be installed, because the binding opens
`libgstreamer-1.0.so.0` when it is first used.

You need:

- Go 1.25 or later;
- Fyne 2.8 (pulled by `go get`);
- the GStreamer runtime, plus the plugins your pipelines use.

On Fedora:

```sh
sudo dnf install gstreamer1 gstreamer1-plugins-base gstreamer1-plugins-good \
                 gstreamer1-plugins-bad-free
```

On Debian/Ubuntu:

```sh
sudo apt install libgstreamer1.0-0 gstreamer1.0-plugins-base \
                 gstreamer1.0-plugins-good gstreamer1.0-plugins-bad
```

On Windows, install GStreamer with the official installer and add its `bin`
directory to the `Path` environment variable. There is no cgo build step
anymore, so the MingW version constraint that applied to go-gst no longer
applies.

> **Note** the binding reports a missing library instead of crashing:
> `gst.Available()` tells whether GStreamer could be loaded, and a pipeline that
> names an element no installed plugin provides returns a `MissingPluginError`
> naming it.

For Mac users, "HomeBrew" is enough (`brew install gstreamer`).

Android, iOS...

> **At this time, although Gstreamer is compatible with Android and iOS, we can't provide documentation on how to compile your applications with Fyne-Streamer - but as soon as we have the solution, it will be presented here.**
>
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

## Development

The player primitives of `gst-purego` (position, duration, seek, properties) are
not published yet, so `go.mod` carries a temporary `replace` directive pointing
to a sibling checkout:

```
replace gitlab.com/metal3d/gst-purego => ../../gst-purego
```

Once the version that contains them is tagged (v0.2.0), the `replace` goes away
and the module requires that version.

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
