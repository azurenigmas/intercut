package media

import (
	"encoding/xml"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Premiere imports the Final Cut Pro 7 XML interchange format. Media is
// already conformed to the sequence, so no proprietary effect is required.
type premiereRate struct {
	NTSC     string `xml:"ntsc"`
	Timebase int    `xml:"timebase"`
}

type premiereVideoFormat struct {
	Rate   premiereRate `xml:"rate"`
	Width  int          `xml:"width"`
	Height int          `xml:"height"`
	Aspect string       `xml:"pixelaspectratio"`
	Fields string       `xml:"fielddominance"`
}

type premiereAudioFormat struct {
	Depth      int `xml:"depth"`
	SampleRate int `xml:"samplerate"`
}

type premiereFile struct {
	ID       string             `xml:"id,attr"`
	Name     string             `xml:"name,omitempty"`
	Path     string             `xml:"pathurl,omitempty"`
	Rate     *premiereRate      `xml:"rate,omitempty"`
	Duration int64              `xml:"duration,omitempty"`
	Media    *premiereFileMedia `xml:"media,omitempty"`
}

type premiereFileMedia struct {
	Video    *premiereVideoFormat `xml:"video>samplecharacteristics,omitempty"`
	Audio    *premiereAudioFormat `xml:"audio>samplecharacteristics,omitempty"`
	Channels int                  `xml:"audio>channelcount,omitempty"`
}

type premiereSourceTrack struct {
	MediaType string `xml:"mediatype"`
	Index     int    `xml:"trackindex"`
}

type premiereClip struct {
	ID       string               `xml:"id,attr"`
	Name     string               `xml:"name"`
	Duration int64                `xml:"duration"`
	Rate     premiereRate         `xml:"rate"`
	Start    int64                `xml:"start"`
	End      int64                `xml:"end"`
	In       int64                `xml:"in"`
	Out      int64                `xml:"out"`
	File     premiereFile         `xml:"file"`
	Source   *premiereSourceTrack `xml:"sourcetrack,omitempty"`
}

type premiereTrack struct {
	Clips  []premiereClip `xml:"clipitem"`
	Enable string         `xml:"enabled"`
	Locked string         `xml:"locked"`
}

type premiereMarker struct {
	Name    string `xml:"name"`
	Comment string `xml:"comment"`
	In      int64  `xml:"in"`
	Out     int64  `xml:"out"`
}

type premiereSequence struct {
	ID       string              `xml:"id,attr"`
	Name     string              `xml:"name"`
	Duration int64               `xml:"duration"`
	Rate     premiereRate        `xml:"rate"`
	Video    premiereVideoFormat `xml:"media>video>format>samplecharacteristics"`
	Picture  premiereTrack       `xml:"media>video>track"`
	Audio    premiereAudioFormat `xml:"media>audio>format>samplecharacteristics"`
	Sound    []premiereTrack     `xml:"media>audio>track"`
	Markers  []premiereMarker    `xml:"marker,omitempty"`
}

func writePremiereXML(path, mediaDirectory string, shots []ReplayShot, width, height, fps int, frames int64, markers []ReplayMarker) error {
	rate := premiereRate{NTSC: "FALSE", Timebase: fps}
	video := premiereVideoFormat{Rate: rate, Width: width, Height: height, Aspect: "square", Fields: "none"}
	audio := premiereAudioFormat{Depth: 16, SampleRate: LiveRate}
	seq := premiereSequence{ID: "sequence-1", Name: "Intercut", Duration: frames, Rate: rate, Video: video, Audio: audio,
		Picture: premiereTrack{Enable: "TRUE", Locked: "FALSE"}}
	for _, marker := range markers {
		seq.Markers = append(seq.Markers, premiereMarker{Name: markerLabel(marker), Comment: markerComment(marker),
			In: marker.InFrame, Out: marker.OutFrame})
	}
	for i, shot := range shots {
		name := fmt.Sprintf("%04d.mp4", i+1)
		file := premiereFile{ID: fmt.Sprintf("file-v%d", i+1), Name: name,
			Path: premiereFileURL(filepath.Join(mediaDirectory, "media", name)), Rate: &rate, Duration: shot.Frames,
			Media: &premiereFileMedia{Video: &video}}
		seq.Picture.Clips = append(seq.Picture.Clips, premiereClip{ID: fmt.Sprintf("shot-%d", i+1),
			Name: shot.Source, Duration: shot.Frames, Rate: rate, Start: shot.Start, End: shot.Start + shot.Frames, Out: shot.Frames, File: file})
	}
	wav := premiereFile{ID: "file-audio", Name: "programme.wav", Path: premiereFileURL(filepath.Join(mediaDirectory, "programme.wav")),
		Rate: &rate, Duration: frames, Media: &premiereFileMedia{Audio: &audio, Channels: 2}}
	for ch := 1; ch <= 2; ch++ {
		clip := premiereClip{ID: fmt.Sprintf("programme-%d", ch), Name: "programme.wav", Duration: frames, Rate: rate,
			End: frames, Out: frames, File: wav, Source: &premiereSourceTrack{MediaType: "audio", Index: ch}}
		seq.Sound = append(seq.Sound, premiereTrack{Clips: []premiereClip{clip}, Enable: "TRUE", Locked: "FALSE"})
		wav = premiereFile{ID: wav.ID}
	}
	doc := struct {
		XMLName  xml.Name         `xml:"xmeml"`
		Version  int              `xml:"version,attr"`
		Sequence premiereSequence `xml:"sequence"`
	}{Version: 5, Sequence: seq}
	data, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(xml.Header+"<!DOCTYPE xmeml>\n"+string(data)+"\n"), 0o644)
}

func premiereFileURL(path string) string {
	path = filepath.ToSlash(path)
	if strings.HasPrefix(path, "//") {
		host, rest, _ := strings.Cut(path[2:], "/")
		return (&url.URL{Scheme: "file", Host: host, Path: "/" + rest}).String()
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Host: "localhost", Path: path}).String()
}
