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

func TestResolutionScalingCustomSlidersAudioAndVideoCopy(t *testing.T) {
	sm4K := protocol.StreamMap{
		VideoIndex:  0,
		VideoWidth:  3840,
		VideoHeight: 2160,
		Is10Bit:     true,
		AudioStreams: []protocol.AudioStream{
			{Index: 1, Codec: "truehd", Channels: 8, Language: "eng", Default: true},
			{Index: 2, Codec: "ac3", Channels: 6, Language: "eng"},
		},
		AudioIndices: []int{1, 2},
	}

	// 1. Linux QSV + 1080p cap must combine scale + hwupload in a single -vf flag
	argsQSVScale, err := BuildEncodeArgsWithOptions("in.mkv", "out.mkv", sm4K, EncodeOptions{
		Encoder:         "hevc_qsv",
		Tier:            protocol.QualityCustom,
		CustomQuality:   20,
		CustomSpeed:     2,
		MaxOutputHeight: 1080,
		QSVDevice:       "/dev/dri/renderD128",
	})
	if err != nil {
		t.Fatalf("QSV scale/custom error: %v", err)
	}
	joinedQSV := joinSlice(argsQSVScale)
	vfCount := 0
	for _, a := range argsQSVScale {
		if a == "-vf" {
			vfCount++
		}
	}
	if vfCount != 1 {
		t.Fatalf("expected exactly 1 -vf flag, got %d in %v", vfCount, argsQSVScale)
	}
	for _, want := range []string{
		"-vf scale='min(iw,1920)':'min(ih,1080)':force_original_aspect_ratio=decrease:force_divisible_by=2,format=p010le,hwupload=extra_hw_frames=64",
		"-c:v hevc_qsv -preset slower -global_quality 21",
	} {
		if !containsSub(joinedQSV, want) {
			t.Fatalf("expected %q in args: %s", want, joinedQSV)
		}
	}

	// 1b. Crop + Scale + Linux QSV hwupload must preserve crop -> scale -> hwupload order in one -vf flag
	argsQSVCropScale, err := BuildEncodeArgsWithOptions("in.mkv", "out.mkv", sm4K, EncodeOptions{
		Encoder:         "hevc_qsv",
		Tier:            protocol.QualityBalanced,
		MaxOutputHeight: 1080,
		CropFilter:      "crop=3840:1600:0:280",
		QSVDevice:       "/dev/dri/renderD128",
	})
	if err != nil {
		t.Fatalf("QSV crop+scale error: %v", err)
	}
	vfCropCount := 0
	for _, a := range argsQSVCropScale {
		if a == "-vf" {
			vfCropCount++
		}
	}
	if vfCropCount != 1 {
		t.Fatalf("expected exactly 1 -vf flag with crop+scale, got %d in %v", vfCropCount, argsQSVCropScale)
	}
	wantCropScaleVF := "-vf crop=3840:1600:0:280,scale='min(iw,1920)':'min(ih,1080)':force_original_aspect_ratio=decrease:force_divisible_by=2,format=p010le,hwupload=extra_hw_frames=64"
	if !containsSub(joinSlice(argsQSVCropScale), wantCropScaleVF) {
		t.Fatalf("expected %q in args: %s", wantCropScaleVF, joinSlice(argsQSVCropScale))
	}

	// 2. Source <= cap must NOT emit scale filter (no upscaling)
	sm720 := sm4K
	sm720.VideoWidth = 1280
	sm720.VideoHeight = 720
	argsNoUpscale, err := BuildEncodeArgsWithOptions("in.mkv", "out.mkv", sm720, EncodeOptions{
		Encoder:         "hevc_nvenc",
		Tier:            protocol.QualityCustom,
		CustomQuality:   24,
		CustomSpeed:     4,
		MaxOutputHeight: 1080,
	})
	if err != nil {
		t.Fatalf("no-upscale error: %v", err)
	}
	joinedNoUpscale := joinSlice(argsNoUpscale)
	if containsSub(joinedNoUpscale, "scale=") {
		t.Fatalf("did not expect scale filter when source 720 <= cap 1080: %s", joinedNoUpscale)
	}
	if !containsSub(joinedNoUpscale, "-c:v hevc_nvenc -preset p4 -rc vbr -cq 28") {
		t.Fatalf("expected custom NVENC preset p4 CQ 28, got: %s", joinedNoUpscale)
	}

	// 3. Lossless-only audio conversion + stereo downmix: stream 0 (truehd 8ch) -> eac3 256k 2ch, stream 1 (ac3) -> copy
	argsLosslessAudio, err := BuildEncodeArgsWithOptions("in.mkv", "out.mkv", sm4K, EncodeOptions{
		Encoder:            "libx265",
		Tier:               protocol.QualityCustom,
		CustomQuality:      22,
		CustomSpeed:        5,
		AudioMode:          protocol.AudioModeLosslessOnly,
		AudioCodec:         protocol.AudioCodecEAC3,
		AudioDownmixStereo: true,
	})
	if err != nil {
		t.Fatalf("lossless audio error: %v", err)
	}
	joinedLossless := joinSlice(argsLosslessAudio)
	for _, want := range []string{
		"-c:v libx265 -preset veryfast -crf 22",
		"-c:a:0 eac3 -b:a:0 256k -ac:a:0 2",
		"-c:a:1 copy",
	} {
		if !containsSub(joinedLossless, want) {
			t.Fatalf("expected %q in lossless audio args: %s", want, joinedLossless)
		}
	}

	// 4. VideoCopy remux + convert_all to Opus (ignores CropFilter and QSV hwupload)
	smCopy := sm4K
	smCopy.VideoCopy = true
	argsRemux, err := BuildEncodeArgsWithOptions("in.mkv", "out.mkv", smCopy, EncodeOptions{
		Encoder:    "copy",
		CropFilter: "crop=3840:1600:0:280",
		AudioMode:  protocol.AudioModeConvertAll,
		AudioCodec: protocol.AudioCodecOpus,
		QSVDevice:  "/dev/dri/renderD128",
	})
	if err != nil {
		t.Fatalf("remux copy error: %v", err)
	}
	joinedRemux := joinSlice(argsRemux)
	if containsSub(joinedRemux, "-init_hw_device") || containsSub(joinedRemux, "-vf ") {
		t.Fatalf("did not expect hw_device or -vf in VideoCopy mode: %s", joinedRemux)
	}
	for _, want := range []string{"-c:v copy", "-c:a:0 libopus -b:a:0 256k", "-c:a:1 libopus -b:a:1 256k"} {
		if !containsSub(joinedRemux, want) {
			t.Fatalf("expected %q in remux args: %s", want, joinedRemux)
		}
	}
}

func TestParseCropDetectAndComputeSafeCrop(t *testing.T) {
	stderr := `
[Parsed_cropdetect_0 @ 0x1234] x1:0 x2:3839 y1:280 y2:1879 w:3840 h:1600 x:0 y:280 pts:100 t:10.00 crop=3840:1600:0:280
[Parsed_cropdetect_0 @ 0x1234] x1:0 x2:3839 y1:279 y2:1879 w:3840 h:1602 x:0 y:278 pts:200 t:20.00 crop=3840:1602:0:278
`
	parsed := ParseCropDetectOutput(stderr)
	if len(parsed) != 2 || parsed[0] != (CropRect{W: 3840, H: 1600, X: 0, Y: 280}) {
		t.Fatalf("unexpected parsed crop rects: %+v", parsed)
	}

	// 1. Standard 4K 2.39:1 letterbox -> exact 3840x1600 crop
	if got := ComputeSafeCrop(3840, 2160, []CropRect{
		{W: 3840, H: 1600, X: 0, Y: 280},
		{W: 3840, H: 1600, X: 0, Y: 280},
	}); got != "crop=3840:1600:0:280" {
		t.Fatalf("expected crop=3840:1600:0:280, got %q", got)
	}

	// 2. Variable-aspect (IMAX) scenes: union covers full 3840x2160 frame -> skip cropping
	if got := ComputeSafeCrop(3840, 2160, []CropRect{
		{W: 3840, H: 1600, X: 0, Y: 280},
		{W: 3840, H: 2160, X: 0, Y: 0},
	}); got != "" {
		t.Fatalf("expected empty crop for mixed IMAX aspect ratio, got %q", got)
	}

	// 3. Dark-frame degenerate sample ignored when real letterbox samples exist
	if got := ComputeSafeCrop(1920, 1080, []CropRect{
		{W: 64, H: 48, X: 900, Y: 500},
		{W: 1920, H: 800, X: 0, Y: 140},
		{W: 1920, H: 800, X: 0, Y: 140},
	}); got != "crop=1920:800:0:140" {
		t.Fatalf("expected crop=1920:800:0:140 ignoring dark frame, got %q", got)
	}

	// 4. Tiny noise crop (<16px removed) ignored
	if got := ComputeSafeCrop(1920, 1080, []CropRect{
		{W: 1916, H: 1076, X: 2, Y: 2},
	}); got != "" {
		t.Fatalf("expected tiny crop to be ignored, got %q", got)
	}

	// 5. Over-aggressive crop (<60% retained) ignored
	if got := ComputeSafeCrop(1920, 1080, []CropRect{
		{W: 1920, H: 600, X: 0, Y: 240},
	}); got != "" {
		t.Fatalf("expected over-aggressive crop to be ignored, got %q", got)
	}

	// 6. Odd coordinates/dimensions safely aligned to even and within bounds
	if got := ComputeSafeCrop(1920, 1080, []CropRect{
		{W: 1919, H: 801, X: 1, Y: 139},
	}); got != "crop=1920:802:0:138" {
		t.Fatalf("expected even-aligned crop=1920:802:0:138, got %q", got)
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
