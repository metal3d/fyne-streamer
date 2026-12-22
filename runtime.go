package streamer

import "metal3d.org/purego/gst"

// GStreamerAvailable reports whether the GStreamer runtime could be loaded.
// Applications can check it before creating a player or viewer, so they can
// show an installation hint instead of failing on the first media operation.
func GStreamerAvailable() bool {
	return gst.Available()
}
