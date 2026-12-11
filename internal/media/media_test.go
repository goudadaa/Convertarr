package media

import (
	"slices"
	"testing"

	"convertarr/internal/protocol"
)

func TestBuildStreamMap(t *testing.T) {
	probe := &ProbeSummary{
		Raw: FFprobeOutput{
			Streams: []FFprobeStream{
				{Index: 0, CodecType: "video", CodecName: "mjpeg", Disposition: FFprobeDisposition{AttachedPic: 1}},
				{Index: 1, CodecType: "video", CodecName: "h264", PixFmt: "yuv420p10le", BitsPerRawSample: "10", ColorPrimaries: "bt2020", ColorTransfer: "smpte2084", ColorSpace: "bt2020nc", ColorRange: "tv"},
				{Index: 2, CodecType: "audio", CodecName: "aac", Tags: map[string]string{"language": "jpn"}, Disposition: FFprobeDisposition{Default: 1}},
				{Index: 3, CodecType: "audio", CodecName: "ac3", Tags: map[string]string{"language": "eng"}},
				{Index: 4, CodecType: "audio", CodecName: "aac", Tags: map[string]string{"language": "fra"}},
				{Index: 5, CodecType: "subtitle", CodecName: "mov_text", Tags: map[string]string{"language": "eng"}},
				{Index: 6, CodecType: "subtitle", CodecName: "ass", Tags: map[string]string{"language": "jpn"}, Disposition: FFprobeDisposition{Forced: 1}},
				{Index: 7, CodecType: "subtitle", CodecName: "subrip", Tags: map[string]string{"language": "spa"}},
				{Index: 8, CodecType: "data", CodecName: "bin_data"},
			},
		},
	}

	sm, err := BuildStreamMap(probe, []string{"eng", "und"}, true, true)
	if err != nil {
		t.Fatalf("BuildStreamMap error: %v", err)
	}
	if sm.VideoIndex != 1 {
		t.Fatalf("expected primary video index 1 (skipping cover art 0), got %d", sm.VideoIndex)
	}
	if !sm.Is10Bit || sm.ColorPrimaries != "bt2020" || sm.ColorTRC != "smpte2084" {
		t.Fatalf("expected 10-bit HDR metadata preserved, got %+v", sm)
	}
	if !slices.Equal(sm.AudioIndices, []int{2, 3}) {
		t.Fatalf("expected audio indices [2 3] (default jpn + eng), got %v", sm.AudioIndices)
	}
	if len(sm.Subtitles) != 2 || sm.Subtitles[0].Index != 5 || sm.Subtitles[0].Codec != "mov_text" || sm.Subtitles[1].Index != 6 {
		t.Fatalf("unexpected subtitles: %+v", sm.Subtitles)
	}

	// Fallback when zero audio languages match and keepDefaultAudio=false
	smFallback, err := BuildStreamMap(probe, []string{"deu"}, false, false)
	if err != nil {
		t.Fatalf("BuildStreamMap fallback error: %v", err)
	}
	if !slices.Equal(smFallback.AudioIndices, []int{2}) {
		t.Fatalf("expected fallback to first audio stream [2], got %v", smFallback.AudioIndices)
	}
}

func TestBuildEncodeArgs(t *testing.T) {
	sm := protocol.StreamMap{
		VideoIndex:     0,
		Is10Bit:        true,
		ColorPrimaries: "bt2020",
		ColorTRC:       "smpte2084",
		ColorSpace:     "bt2020nc",
		AudioIndices:   []int{1},
		Subtitles: []protocol.SubtitleStream{
			{Index: 2, Codec: "mov_text"},
			{Index: 3, Codec: "subrip"},
		},
	}

	args, err := BuildEncodeArgs("in.mp4", "out.mkv", "hevc_nvenc", protocol.QualityHighFidelity, sm, `-max_muxing_queue_size 1024`)
	if err != nil {
		t.Fatalf("BuildEncodeArgs error: %v", err)
	}

	joined := joinSlice(args)
	for _, want := range []string{
		"-c:v hevc_nvenc",
		"-preset p7",
		"-cq 24",
		"-multipass fullres",
		"-rc-lookahead 32",
		"-spatial-aq 1",
		"-temporal-aq 1",
		"-b_ref_mode middle",
		"-pix_fmt p010le",
		"-profile:v main10",
		"-color_primaries bt2020",
		"-c:a copy",
		"-c:s:0 srt",
		"-c:s:1 copy",
		"-max_muxing_queue_size 1024",
		"-progress pipe:1",
	} {
		if !containsSub(joined, want) {
			t.Fatalf("expected %q in args: %s", want, joined)
		}
	}

	argsQSV, err := BuildEncodeArgsWithDevice("in.mkv", "out.mkv", "hevc_qsv", protocol.QualityCompact, sm, "", "")
	if err != nil {
		t.Fatalf("QSV BuildEncodeArgs error: %v", err)
	}
	if !containsSub(joinSlice(argsQSV), "-c:v hevc_qsv -preset faster -global_quality 29") {
		t.Fatalf("unexpected QSV args: %v", argsQSV)
	}

	// Linux QSV with DRM render device (10-bit and 8-bit)
	argsQSVLinux10, err := BuildEncodeArgsWithDevice("in.mkv", "out.mkv", "hevc_qsv", protocol.QualityBalanced, sm, "", "/dev/dri/renderD128")
	if err != nil {
		t.Fatalf("Linux QSV 10-bit error: %v", err)
	}
	for _, want := range []string{
		"-init_hw_device qsv=hw:/dev/dri/renderD128",
		"-filter_hw_device hw",
		"-vf format=p010le,hwupload=extra_hw_frames=64",
		"-c:v hevc_qsv -preset medium -global_quality 25 -profile:v main10",
	} {
		if !containsSub(joinSlice(argsQSVLinux10), want) {
			t.Fatalf("expected %q in Linux QSV 10-bit args: %v", want, argsQSVLinux10)
		}
	}

	sm8 := sm
	sm8.Is10Bit = false
	argsQSVLinux8, err := BuildEncodeArgsWithDevice("in.mkv", "out.mkv", "hevc_qsv", protocol.QualityBalanced, sm8, "", "/dev/dri/renderD128")
	if err != nil {
		t.Fatalf("Linux QSV 8-bit error: %v", err)
	}
	if !containsSub(joinSlice(argsQSVLinux8), "-vf format=nv12,hwupload=extra_hw_frames=64") {
		t.Fatalf("expected nv12 hwupload in Linux QSV 8-bit args: %v", argsQSVLinux8)
	}

	argsCPU, err := BuildEncodeArgs("in.mkv", "out.mkv", "libx265", protocol.QualityBalanced, sm, "")
	if err != nil {
		t.Fatalf("CPU BuildEncodeArgs error: %v", err)
	}
	if !containsSub(joinSlice(argsCPU), "-c:v libx265 -preset slow -crf 24 -pix_fmt yuv420p10le") {
		t.Fatalf("unexpected CPU args: %v", argsCPU)
	}

	// AV1 NVENC
	argsAV1NV, err := BuildEncodeArgsWithDevice("in.mkv", "out.mkv", "av1_nvenc", protocol.QualityBalanced, sm, "", "")
	if err != nil {
		t.Fatalf("AV1 NVENC error: %v", err)
	}
	joinedAV1NV := joinSlice(argsAV1NV)
	for _, want := range []string{"-c:v av1_nvenc", "-preset p6", "-cq 30", "-multipass fullres", "-pix_fmt p010le"} {
		if !containsSub(joinedAV1NV, want) {
			t.Fatalf("expected %q in AV1 NVENC args: %s", want, joinedAV1NV)
		}
	}
	if containsSub(joinedAV1NV, "main10") {
		t.Fatalf("AV1 NVENC should not pass HEVC main10 profile: %s", joinedAV1NV)
	}

	// AV1 QSV (without and with Linux DRM device)
	argsAV1QSVWin, err := BuildEncodeArgsWithDevice("in.mkv", "out.mkv", "av1_qsv", protocol.QualityHighFidelity, sm, "", "")
	if err != nil {
		t.Fatalf("AV1 QSV Windows error: %v", err)
	}
	if !containsSub(joinSlice(argsAV1QSVWin), "-c:v av1_qsv -preset slower -global_quality 24 -pix_fmt p010le") {
		t.Fatalf("unexpected AV1 QSV Windows args: %v", argsAV1QSVWin)
	}

	argsAV1QSVLinux, err := BuildEncodeArgsWithDevice("in.mkv", "out.mkv", "av1_qsv", protocol.QualityCompact, sm8, "", "/dev/dri/renderD128")
	if err != nil {
		t.Fatalf("AV1 QSV Linux error: %v", err)
	}
	for _, want := range []string{
		"-init_hw_device qsv=hw:/dev/dri/renderD128",
		"-vf format=nv12,hwupload=extra_hw_frames=64",
		"-c:v av1_qsv -preset faster -global_quality 34",
	} {
		if !containsSub(joinSlice(argsAV1QSVLinux), want) {
			t.Fatalf("expected %q in AV1 QSV Linux args: %v", want, argsAV1QSVLinux)
		}
	}

	// AV1 CPU (SVT-AV1)
	argsAV1CPU, err := BuildEncodeArgsWithDevice("in.mkv", "out.mkv", "libsvtav1", protocol.QualityBalanced, sm, "", "")
	if err != nil {
		t.Fatalf("AV1 CPU error: %v", err)
	}
	if !containsSub(joinSlice(argsAV1CPU), "-c:v libsvtav1 -preset 6 -crf 30 -pix_fmt yuv420p10le") {
		t.Fatalf("unexpected AV1 CPU args: %v", argsAV1CPU)
	}
}

func TestParseProgressLine(t *testing.T) {
	var state ProgressState
	lines := []string{
		"fps=84.5",
		"out_time_us=50000000",
		"speed=2.0x",
		"progress=continue",
	}
	var done bool
	for _, l := range lines {
		done = ParseProgressLine(l, 100.0, &state)
	}
	if !done {
		t.Fatal("expected progress=continue to signal block end")
	}
	if state.Percent != 50.0 || state.FPS != 84.5 || state.ETASec != 25 {
		t.Fatalf("unexpected progress state: %+v", state)
	}

	ParseProgressLine("progress=end", 100.0, &state)
	if state.Percent != 100.0 || state.ETASec != 0 {
		t.Fatalf("expected 100%% on progress=end, got %+v", state)
	}
}

func joinSlice(s []string) string {
	out := ""
	for i, item := range s {
		if i > 0 {
			out += " "
		}
		out += item
	}
	return out
}

func containsSub(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && indexStr(haystack, needle) >= 0)
}

func indexStr(s, sub string) int {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
