package mpegts

import (
	"bytes"
	"fmt"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"

	"github.com/bluenviron/mediamtx/internal/unit"
)

// maxPTSDTSOffset is the maximum accepted distance between PTS and DTS (10 seconds at 90khz).
// A source exceeding it (or with DTS greater than PTS) is treated as carrying no DTS.
const maxPTSDTSOffset = 10 * 90000

// sourceDTSOffset returns PTS minus DTS of a PES packet. Both values are 33-bit and may wrap.
func sourceDTSOffset(pts int64, dts int64) (int64, bool) {
	offset := (pts - dts) & (1<<33 - 1)
	if offset > maxPTSDTSOffset {
		return 0, false
	}
	return offset, true
}

// monotonicDTS provides DTS values that never go backwards.
type monotonicDTS struct {
	filled bool
	prev   int64
}

// process returns the DTS of the source. A source DTS that is missing or goes backwards is
// ignored and PTS is used in its place, as it was before source DTS were carried; therefore a
// stream with broken DTS and increasing PTS is still readable.
func (m *monotonicDTS) process(u *unit.Unit) (int64, error) {
	dts := u.PTS
	if u.HasDTS {
		if source := u.PTS - u.PTSDTSOffset; !m.filled || source >= m.prev {
			dts = source
		}
	}

	if m.filled && dts < m.prev {
		return 0, errDTSBackwards(m.prev, dts)
	}

	m.filled = true
	m.prev = dts
	return dts, nil
}

func errDTSBackwards(prev int64, dts int64) error {
	return fmt.Errorf("DTS is not monotonically increasing, was %v, now is %v", prev, dts)
}

// h264DTS provides the DTS of H264 access units.
//
// For interlaced streams (frame_mbs_only_flag = 0) h264.DTSExtractor returns DTS = PTS, which is
// wrong with reordered pictures, therefore the DTS of the source is used.
// Everything else is handled by h264.DTSExtractor, as before.
type h264DTS struct {
	interlaced bool
	sps        []byte // last SPS, parsed only when it changes
	source     monotonicDTS
	extractor  *h264.DTSExtractor
}

func (d *h264DTS) parseSPS(nalu []byte) {
	if bytes.Equal(nalu, d.sps) {
		return
	}
	d.sps = append(d.sps[:0], nalu...)

	var sps h264.SPS
	if sps.Unmarshal(nalu) == nil {
		d.interlaced = !sps.FrameMbsOnlyFlag
	}
}

func (d *h264DTS) process(u *unit.Unit) (int64, error) {
	au := u.Payload.(unit.PayloadH264)

	for _, nalu := range au {
		if h264.NALUType(nalu[0]&0x1F) == h264.NALUTypeSPS {
			d.parseSPS(nalu)
		}
	}

	if d.interlaced {
		// a later progressive sequence must not resume from the old state
		d.extractor = nil
		return d.source.process(u)
	}

	// a new extractor does not know the DTS emitted before it (interlaced -> progressive)
	switched := d.extractor == nil && d.source.filled

	if d.extractor == nil {
		d.extractor = &h264.DTSExtractor{}
		d.extractor.Initialize()
	}

	dts, err := d.extractor.Extract(au, u.PTS)
	if err != nil {
		return 0, err
	}

	if switched && dts < d.source.prev {
		return 0, errDTSBackwards(d.source.prev, dts)
	}

	d.source = monotonicDTS{filled: true, prev: dts}
	return dts, nil
}
