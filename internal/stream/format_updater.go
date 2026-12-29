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
func updateParameterSet(current []byte, nalu []byte) ([]byte, bool) {
	if len(nalu) > maxParameterSetSize || bytes.Equal(nalu, current) {
		return current, false
	}
	return bytes.Clone(nalu), true
}

type formatUpdater func(outFormat format.Format, payload unit.Payload, updateOutDesc func(func()))

func formatUpdaterH265(outFormat format.Format, payload unit.Payload, updateOutDesc func(func())) {
	formatH265 := outFormat.(*format.H265)
	au := payload.(unit.PayloadH265)

	vps, sps, pps := formatH265.VPS, formatH265.SPS, formatH265.PPS
	update := false

	for _, nalu := range au {
		typ := h265.NALUType((nalu[0] >> 1) & 0b111111)

		switch typ {
		case h265.NALUType_VPS_NUT:
			if v, ok := updateParameterSet(formatH265.VPS, nalu); ok {
				vps = v
				update = true
			}

		case h265.NALUType_SPS_NUT:
			if v, ok := updateParameterSet(formatH265.SPS, nalu); ok {
				sps = v
				update = true
			}

		case h265.NALUType_PPS_NUT:
			if v, ok := updateParameterSet(formatH265.PPS, nalu); ok {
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
}

func formatUpdaterH264(outFormat format.Format, payload unit.Payload, updateOutDesc func(func())) {
	formatH264 := outFormat.(*format.H264)
	au := payload.(unit.PayloadH264)

	sps, pps := formatH264.SPS, formatH264.PPS
	update := false

	for _, nalu := range au {
		typ := h264.NALUType(nalu[0] & 0x1F)

		switch typ {
		case h264.NALUTypeSPS:
			if v, ok := updateParameterSet(sps, nalu); ok {
				sps = v
				update = true
			}

		case h264.NALUTypePPS:
			if v, ok := updateParameterSet(pps, nalu); ok {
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
}

func formatUpdaterMPEG4Video(outFormat format.Format, payload unit.Payload, updateOutDesc func(func())) {
	formatMPEG4Video := outFormat.(*format.MPEG4Video)
	frame := payload.(unit.PayloadMPEG4Video)

	if bytes.HasPrefix(frame, []byte{0, 0, 1, byte(mpeg4video.VisualObjectSequenceStartCode)}) {
		end := bytes.Index(frame[4:], []byte{0, 0, 1, byte(mpeg4video.GroupOfVOPStartCode)})
		if end < 0 {
			return
		}
		if conf, ok := updateParameterSet(formatMPEG4Video.Config, frame[:end+4]); ok {
			updateOutDesc(func() {
				formatMPEG4Video.Config = conf
			})
		}
	}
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
		return formatUpdater(func(_ format.Format, _ unit.Payload, _ func(func())) {
		})
	}
}
