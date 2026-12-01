package video

import (
	"bytes"
	"text/template"

	streamer "github.com/metal3d/fyne-streamer"
	"github.com/metal3d/fyne-streamer/internal/utils"
	"gitlab.com/metal3d/gst-purego"
)

// SetPipelineFromString creates a pipeline from a string. The string is a GStreamer pipeline description
// that is a template (text/template) with the ElementMap as data. So you can use the
// ElementName constants in the template.
//
// It also supports comments starting with #.
//
// It is mandatory to provide at least an "appsink" element named with AppSinkElementName.
//
// You can also provide other elements that the viewer will manage.
// Use provided const names for the elements: InputElementName, DecodeElementName,
// VideoRateElementName, ImageEncoderElementName, AppSinkElementName.
//
// For example, getting the webcam stream can be done with:
//
//	pipeline := `
//	    autovideosrc name={{ .InputElementName }} ! # the input, a video test
//	    videoconvert n-threads=4 ! # convert to something usable
//	    videorate name={{ .VideoRateElementName }} max-rate=30 ! # fix the framerate
//	    # encode to jpeg (or png), mandatory for appsink
//	    jpegenc name={{ .ImageEncoderElementName }} quality=80 !
//	    # the appsink (mandatory)
//	    appsink name={{ .AppSinkElementName }} drop=true max-lateness=33333 sync=true
//	    `
//	v.SetPipelineFromString(pipeline)
//
// Note that the appsink element max-lateness property is set to 33333 nanoseconds, which is the equivalent of 30 fps. This argument is modified by the Video element if needed.
func (v *Viewer) SetPipelineFromString(pipeline string) error {
	v.opMu.Lock()
	defer v.opMu.Unlock()

	return v.setPipelineFromString(pipeline)
}

// setPipelineFromString is the locked part of SetPipelineFromString: Open
// builds its own pipeline and must not take opMu again. opMu must be held.
func (v *Viewer) setPipelineFromString(pipeline string) error {
	tpl, err := template.New("pipeline").Parse(pipeline)
	if err != nil {
		return err
	}
	buf := new(bytes.Buffer)
	if err := tpl.Execute(buf, streamer.ElementMap); err != nil {
		return err
	}

	pipelineObject, err := utils.NewPipelineFromString(buf.String())
	if err != nil {
		return err
	}

	return v.setPipeline(pipelineObject)
}

// SetPipeline creates a pipeline from a gst.Element. As for SetPipelineFromString,
// it is mandatory to provide at least an "appsink" element named with AppSinkElementName.
//
// You can also provide other elements that the viewer will manage.
// Use provided const names for the elements: InputElementName, DecodeElementName,
// VideoRateElementName, ImageEncoderElementName, AppSinkElementName.
//
// The previous pipeline, if any, is released.
func (v *Viewer) SetPipeline(pipeline *gst.Element) error {
	v.opMu.Lock()
	defer v.opMu.Unlock()

	return v.setPipeline(pipeline)
}

// setPipeline is the locked part of SetPipeline. opMu must be held.
func (v *Viewer) setPipeline(pipeline *gst.Element) error {
	v.reset()

	v.mu.Lock()
	v.pipeline = pipeline
	v.mu.Unlock()

	if err := v.registerElements(); err != nil {
		v.reset()

		return err
	}

	v.createBus()

	return nil
}
