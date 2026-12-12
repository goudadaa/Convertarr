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
	var firstAudio *FFprobeStream
	totalAudio := 0
	totalSubs := 0

	for i := range probe.Raw.Streams {
		s := &probe.Raw.Streams[i]
		switch s.CodecType {
		case "video":
			if s.Disposition.AttachedPic == 1 {
				continue
			}
			if !foundVideo {
				foundVideo = true
				sm.VideoIndex = s.Index
				sm.VideoCodec = strings.ToLower(s.CodecName)
				sm.VideoWidth = s.Width
				sm.VideoHeight = s.Height
				sm.PixFmt = strings.ToLower(s.PixFmt)
				sm.Is10Bit = is10BitStream(*s)
				sm.ColorPrimaries = cleanColorTag(s.ColorPrimaries)
				sm.ColorTRC = cleanColorTag(s.ColorTransfer)
				sm.ColorSpace = cleanColorTag(s.ColorSpace)
				sm.ColorRange = cleanColorTag(s.ColorRange)
			}

		case "audio":
			totalAudio++
			if firstAudio == nil {
				firstAudio = s
			}
			lang := streamLanguage(s.Tags)
			_, langMatch := langSet[lang]
			defaultMatch := keepDefaultAudio && s.Disposition.Default == 1
			if langMatch || defaultMatch {
				sm.AudioIndices = append(sm.AudioIndices, s.Index)
				sm.AudioStreams = append(sm.AudioStreams, protocol.AudioStream{
					Index:    s.Index,
					Codec:    strings.ToLower(s.CodecName),
					Channels: s.Channels,
					Language: lang,
					Default:  s.Disposition.Default == 1,
				})
			}

		case "subtitle":
			totalSubs++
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
	if len(sm.AudioIndices) == 0 && firstAudio != nil {
		sm.AudioIndices = []int{firstAudio.Index}
		sm.AudioStreams = []protocol.AudioStream{{
			Index:    firstAudio.Index,
			Codec:    strings.ToLower(firstAudio.CodecName),
			Channels: firstAudio.Channels,
			Language: streamLanguage(firstAudio.Tags),
			Default:  firstAudio.Disposition.Default == 1,
		}}
	}

	sm.DroppedAudioCount = max(0, totalAudio-len(sm.AudioStreams))
	sm.DroppedSubCount = max(0, totalSubs-len(sm.Subtitles))
	return sm, nil
}

// IsLosslessAudioCodec reports whether codec is an uncompressed or lossless audio format
// typically targeted for space savings or broader player compatibility.
func IsLosslessAudioCodec(codec string) bool {
	c := strings.ToLower(strings.TrimSpace(codec))
	if strings.HasPrefix(c, "pcm_") {
		return true
	}
	switch c {
	case "truehd", "dts", "dca", "flac", "alac", "mlp":
		return true
	default:
		return false
	}
}

func matchesTargetAudioCodec(src string, target protocol.AudioCodec) bool {
	c := strings.ToLower(strings.TrimSpace(src))
	switch target {
	case protocol.AudioCodecOpus:
		return c == "opus"
	case protocol.AudioCodecAAC:
		return c == "aac"
	default:
		return c == "eac3"
	}
}

// ShouldTranscodeAudioStream decides whether an individual audio stream requires re-encoding.
func ShouldTranscodeAudioStream(a protocol.AudioStream, mode protocol.AudioMode, targetCodec protocol.AudioCodec, downmix bool) bool {
	switch mode {
	case protocol.AudioModeLosslessOnly:
		return IsLosslessAudioCodec(a.Codec)
	case protocol.AudioModeConvertAll:
		if targetCodec == "" {
			targetCodec = protocol.AudioCodecEAC3
		}
		return !matchesTargetAudioCodec(a.Codec, targetCodec) || (downmix && a.Channels > 2)
	default:
		return false
	}
}

// AudioNeedsTranscode reports whether any kept audio stream will be re-encoded under the given policy.
func AudioNeedsTranscode(streams []protocol.AudioStream, mode protocol.AudioMode, targetCodec protocol.AudioCodec, downmix bool) bool {
	if mode == "" || mode == protocol.AudioModeCopy || len(streams) == 0 {
		return false
	}
	for _, a := range streams {
		if ShouldTranscodeAudioStream(a, mode, targetCodec, downmix) {
			return true
		}
	}
	return false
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
