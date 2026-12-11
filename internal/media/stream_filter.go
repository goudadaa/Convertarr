package media

import (
	"fmt"
	"strings"

	"convertarr/internal/protocol"
)

// BuildStreamMap selects the primary video stream (excluding cover art/attached_pic),
// matching audio streams (with fallback to first audio stream), and matching/forced subtitle streams.
func BuildStreamMap(probe *ProbeSummary, keepLanguages []string, keepDefaultAudio, keepForcedSubs bool) (protocol.StreamMap, error) {
	if probe == nil {
		return protocol.StreamMap{}, fmt.Errorf("probe summary is nil")
	}

	langSet := make(map[string]struct{}, len(keepLanguages))
	for _, l := range keepLanguages {
		norm := normalizeLang(l)
		if norm != "" {
			langSet[norm] = struct{}{}
		}
	}

	var sm protocol.StreamMap
	foundVideo := false
	firstAudioIdx := -1

	for _, s := range probe.Raw.Streams {
		switch s.CodecType {
		case "video":
			if s.Disposition.AttachedPic == 1 {
				continue
			}
			if !foundVideo {
				foundVideo = true
				sm.VideoIndex = s.Index
				sm.VideoCodec = strings.ToLower(s.CodecName)
				sm.PixFmt = strings.ToLower(s.PixFmt)
				sm.Is10Bit = is10BitStream(s)
				sm.ColorPrimaries = cleanColorTag(s.ColorPrimaries)
				sm.ColorTRC = cleanColorTag(s.ColorTransfer)
				sm.ColorSpace = cleanColorTag(s.ColorSpace)
				sm.ColorRange = cleanColorTag(s.ColorRange)
			}

		case "audio":
			if firstAudioIdx == -1 {
				firstAudioIdx = s.Index
			}
			lang := streamLanguage(s.Tags)
			_, langMatch := langSet[lang]
			defaultMatch := keepDefaultAudio && s.Disposition.Default == 1
			if langMatch || defaultMatch {
				sm.AudioIndices = append(sm.AudioIndices, s.Index)
			}

		case "subtitle":
			lang := streamLanguage(s.Tags)
			_, langMatch := langSet[lang]
			forcedMatch := keepForcedSubs && s.Disposition.Forced == 1
			if langMatch || forcedMatch {
				sm.Subtitles = append(sm.Subtitles, protocol.SubtitleStream{
					Index:    s.Index,
					Codec:    strings.ToLower(s.CodecName),
					Language: lang,
					Forced:   s.Disposition.Forced == 1,
				})
			}
		}
	}

	if !foundVideo {
		return sm, fmt.Errorf("no primary video stream found")
	}

	// Fallback: never strip all audio if the source has audio.
	if len(sm.AudioIndices) == 0 && firstAudioIdx != -1 {
		sm.AudioIndices = []int{firstAudioIdx}
	}

	return sm, nil
}

func is10BitStream(s FFprobeStream) bool {
	if s.BitsPerRawSample == "10" {
		return true
	}
	pf := strings.ToLower(s.PixFmt)
	return strings.Contains(pf, "10le") || strings.Contains(pf, "10be") || strings.Contains(pf, "p010")
}

func cleanColorTag(v string) string {
	v = strings.TrimSpace(strings.ToLower(v))
	if v == "" || v == "unknown" || v == "reserved" {
		return ""
	}
	return v
}

func streamLanguage(tags map[string]string) string {
	for k, v := range tags {
		if strings.EqualFold(k, "language") {
			if norm := normalizeLang(v); norm != "" {
				return norm
			}
		}
	}
	return "und"
}

func normalizeLang(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	switch l {
	case "":
		return ""
	case "en":
		return "eng"
	case "es":
		return "spa"
	case "fr":
		return "fra"
	case "de":
		return "deu"
	case "ja":
		return "jpn"
	case "ko":
		return "kor"
	case "zh":
		return "zho"
	case "it":
		return "ita"
	case "pt":
		return "por"
	case "ru":
		return "rus"
	default:
		return l
	}
}
