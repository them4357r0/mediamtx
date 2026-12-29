package stream

import (
	"bytes"

	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4video"

	"github.com/bluenviron/mediamtx/internal/unit"
)

// maximum size of the parameter sets and of the codec configurations that are kept. Real ones are
// shorter than 1 KiB. Larger ones are ignored, and the kept ones are copies, since a slice of a unit
// keeps the whole unit in memory.
const maxParameterSetSize = 16 * 1024

// updateParameterSet tells whether a parameter set must replace the current one, and returns a copy of it.
// oversized is set when the parameter set is ignored because of its size.
func updateParameterSet(current []byte, nalu []byte, oversized *bool) ([]byte, bool) {
	if len(nalu) > maxParameterSetSize {
		*oversized = true
		return current, false
	}
	if bytes.Equal(nalu, current) {
		return current, false
	}
	return bytes.Clone(nalu), true
}

// a formatUpdater returns true when it has ignored an oversized parameter set.
type formatUpdater func(outFormat format.Format, payload unit.Payload, updateOutDesc func(func())) bool

func formatUpdaterH265(outFormat format.Format, payload unit.Payload, updateOutDesc func(func())) bool {
	oversized := false
	formatH265 := outFormat.(*format.H265)
	au := payload.(unit.PayloadH265)

	vps, sps, pps := formatH265.VPS, formatH265.SPS, formatH265.PPS
	update := false

	for _, nalu := range au {
		typ := h265.NALUType((nalu[0] >> 1) & 0b111111)

		switch typ {
		case h265.NALUType_VPS_NUT:
			if v, ok := updateParameterSet(formatH265.VPS, nalu, &oversized); ok {
				vps = v
				update = true
			}

		case h265.NALUType_SPS_NUT:
			if v, ok := updateParameterSet(formatH265.SPS, nalu, &oversized); ok {
				sps = v
				update = true
			}

		case h265.NALUType_PPS_NUT:
			if v, ok := updateParameterSet(formatH265.PPS, nalu, &oversized); ok {
				pps = v
				update = true
			}
		}
	}

	if update {
		updateOutDesc(func() {
			formatH265.VPS = vps
			formatH265.SPS = sps
			formatH265.PPS = pps
		})
	}

	return oversized
}

func formatUpdaterH264(outFormat format.Format, payload unit.Payload, updateOutDesc func(func())) bool {
	oversized := false
	formatH264 := outFormat.(*format.H264)
	au := payload.(unit.PayloadH264)

	sps, pps := formatH264.SPS, formatH264.PPS
	update := false

	for _, nalu := range au {
		typ := h264.NALUType(nalu[0] & 0x1F)

		switch typ {
		case h264.NALUTypeSPS:
			if v, ok := updateParameterSet(sps, nalu, &oversized); ok {
				sps = v
				update = true
			}

		case h264.NALUTypePPS:
			if v, ok := updateParameterSet(pps, nalu, &oversized); ok {
				pps = v
				update = true
			}
		}
	}

	if update {
		updateOutDesc(func() {
			formatH264.SPS = sps
			formatH264.PPS = pps
		})
	}

	return oversized
}

func formatUpdaterMPEG4Video(outFormat format.Format, payload unit.Payload, updateOutDesc func(func())) bool {
	oversized := false
	formatMPEG4Video := outFormat.(*format.MPEG4Video)
	frame := payload.(unit.PayloadMPEG4Video)

	if bytes.HasPrefix(frame, []byte{0, 0, 1, byte(mpeg4video.VisualObjectSequenceStartCode)}) {
		end := bytes.Index(frame[4:], []byte{0, 0, 1, byte(mpeg4video.GroupOfVOPStartCode)})
		if end < 0 {
			return false
		}
		if conf, ok := updateParameterSet(formatMPEG4Video.Config, frame[:end+4], &oversized); ok {
			updateOutDesc(func() {
				formatMPEG4Video.Config = conf
			})
		}
	}

	return oversized
}

func newFormatUpdater(outFormat format.Format) formatUpdater {
	switch outFormat.(type) {
	case *format.H265:
		return formatUpdaterH265

	case *format.H264:
		return formatUpdaterH264

	case *format.MPEG4Video:
		return formatUpdaterMPEG4Video

	default:
		return formatUpdater(func(_ format.Format, _ unit.Payload, _ func(func())) bool {
			return false
		})
	}
}
