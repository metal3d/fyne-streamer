package main

import (
	"encoding/json"
	"fmt"
	"image"
	"net/http"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"
	"github.com/metal3d/fyne-streamer/video"
)

const peerTubeURL = "https://video.blender.org"

var _ fyne.CanvasObject = (*videoListElement)(nil)
var _ fyne.Widget = (*videoListElement)(nil)

type peerTubeVideo struct {
	Name          string `json:"name"`
	Id            uint   `json:"id"`
	ThumbnailPath string `json:"thumbnailPath"`
	Thumbnail     image.Image
	VideoURL      string
}
type videoListElement struct {
	widget.BaseWidget
	Label *widget.Label
	Image *canvas.Image
}

func newVideoListElement() *videoListElement {
	v := &videoListElement{
		Label: widget.NewLabel(""),
		Image: canvas.NewImageFromImage(image.NewRGBA(image.Rect(0, 0, 1, 1))),
	}
	v.ExtendBaseWidget(v)
	v.Label.Wrapping = fyne.TextWrapWord
	v.Image.FillMode = canvas.ImageFillContain
	v.Image.ScaleMode = canvas.ImageScaleFastest
	v.Image.SetMinSize(fyne.NewSize(90, 75))

	return v
}

func (v *videoListElement) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(
		container.NewBorder(
			nil, nil,
			v.Image, nil,
			v.Label,
		),
	)
}

func (v *videoListElement) SetVideoInfo(video *peerTubeVideo) {
	v.Label.SetText(video.Name)
	v.Image.Image = video.Thumbnail
}

// newPeerTubeList builds the list widget from the videos that were downloaded.
// Creating widgets is a Fyne operation: call it on the main goroutine.
func newPeerTubeList(videos map[string]peerTubeVideo, videoWidget *video.Player, w fyne.Window) *widget.List {
	videotitles := func() []string {
		titles := make([]string, len(videos))
		i := 0
		for k := range videos {
			titles[i] = k
			i++
		}

		return titles
	}()

	list := widget.NewList(func() int {
		return len(videos)
	}, func() fyne.CanvasObject {
		return newVideoListElement()
	}, func(id widget.ListItemID, element fyne.CanvasObject) {
		e := element.(*videoListElement)
		video := videos[videotitles[id]]
		e.SetVideoInfo(&video)
	})
	list.OnSelected = func(id widget.ListItemID) {
		u, err := storage.ParseURI(videos[videotitles[id]].VideoURL)
		if err != nil {
			dialog.ShowError(err, w)

			return
		}
		w.SetTitle(videotitles[id])

		// Opening and starting a stream waits for the pipeline: keep it off the
		// UI thread. Open replaces the previous stream on its own.
		go func() {
			if err := videoWidget.Open(u); err != nil {
				fyne.Do(func() {
					dialog.ShowError(err, w)
				})

				return
			}
			_ = videoWidget.Play()
		}()
	}

	return list
}

func getPeerTubeVideos() (map[string]peerTubeVideo, error) {
	resp, err := http.Get(peerTubeURL + "/api/v1/video-channels/blender_open_movies/videos?count=100&sort=publishedAt")
	if err != nil {
		return nil, fmt.Errorf("cannot reach PeerTube: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	videos := struct {
		Data []peerTubeVideo `json:"data"`
	}{}
	if err := json.NewDecoder(resp.Body).Decode(&videos); err != nil {
		return nil, fmt.Errorf("cannot read the PeerTube answer: %w", err)
	}

	videoMap := make(map[string]peerTubeVideo)
	for _, video := range videos.Data {
		video.VideoURL, err = getVideoURL(video.Id)
		if err != nil {
			return nil, err
		}
		video.Thumbnail = getThumbnail(video.ThumbnailPath)
		videoMap[video.Name] = video
	}

	return videoMap, nil
}

// getThumbnail downloads a thumbnail. A missing thumbnail is not an error: the
// entry is still readable without its image.
func getThumbnail(path string) image.Image {
	resp, err := http.Get(peerTubeURL + path)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()

	thumbnail, _, err := image.Decode(resp.Body)
	if err != nil {
		fyne.LogError("failed to decode a thumbnail", err)

		return nil
	}

	return thumbnail
}

func getVideoURL(id uint) (string, error) {
	resp, err := http.Get(fmt.Sprintf("%s/api/v1/videos/%d", peerTubeURL, id))
	if err != nil {
		return "", fmt.Errorf("cannot get the video URL: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	video := struct {
		Files []struct {
			FileURL string `json:"fileUrl"`
		} `json:"files"`
	}{}
	if err := json.NewDecoder(resp.Body).Decode(&video); err != nil {
		return "", fmt.Errorf("cannot read the video description: %w", err)
	}
	if len(video.Files) == 0 {
		return "", fmt.Errorf("no file for the video %d", id)
	}

	return video.Files[0].FileURL, nil
}
