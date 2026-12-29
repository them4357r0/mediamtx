package stream

import (
	"runtime"
	"testing"

	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/unit"
)

func heapAlloc() uint64 {
	var s runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&s)
	return s.HeapAlloc
}

func TestFormatUpdaterMemory(t *testing.T) {
	const tracks = 20

	// a NALU or configuration that is a slice of a large unit
	inLargeUnit := func(v ...byte) []byte {
		au := make([]byte, 1024*1024)
		return au[:copy(au, v)]
	}

	large := func(v ...byte) []byte {
		ret := make([]byte, 2*1024*1024)
		copy(ret, v)
		return ret
	}

	mpeg4Frame := func(config []byte) []byte {
		return append(config, 0, 0, 1, 0xB3)
	}

	for _, ca := range []struct {
		name   string
		format func() format.Format
		small  func() unit.Payload
		large  func() unit.Payload
		check  func(*testing.T, format.Format)
	}{
		{
			"h264",
			func() format.Format { return &format.H264{} },
			func() unit.Payload { return unit.PayloadH264{inLargeUnit(0x67, 1), inLargeUnit(0x68, 2)} },
			func() unit.Payload { return unit.PayloadH264{large(0x67), large(0x68)} },
			func(t *testing.T, f format.Format) {
				require.Equal(t, []byte{0x67, 1}, f.(*format.H264).SPS)
				require.Equal(t, []byte{0x68, 2}, f.(*format.H264).PPS)
			},
		},
		{
			"h265",
			func() format.Format { return &format.H265{} },
			func() unit.Payload {
				return unit.PayloadH265{inLargeUnit(0x40, 1), inLargeUnit(0x42, 2), inLargeUnit(0x44, 3)}
			},
			func() unit.Payload { return unit.PayloadH265{large(0x40), large(0x42), large(0x44)} },
			func(t *testing.T, f format.Format) {
				require.Equal(t, []byte{0x40, 1}, f.(*format.H265).VPS)
				require.Equal(t, []byte{0x42, 2}, f.(*format.H265).SPS)
				require.Equal(t, []byte{0x44, 3}, f.(*format.H265).PPS)
			},
		},
		{
			"mpeg4 video",
			func() format.Format { return &format.MPEG4Video{} },
			func() unit.Payload {
				au := inLargeUnit(mpeg4Frame([]byte{0, 0, 1, 0xB0, 1})...)
				return unit.PayloadMPEG4Video(au)
			},
			func() unit.Payload {
				return unit.PayloadMPEG4Video(mpeg4Frame(large(0, 0, 1, 0xB0)))
			},
			func(t *testing.T, f format.Format) {
				require.Equal(t, []byte{0, 0, 1, 0xB0, 1}, f.(*format.MPEG4Video).Config)
			},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			before := heapAlloc()

			var formats []format.Format
			for range tracks {
				f := ca.format()
				update := newFormatUpdater(f)
				update(f, ca.small(), func(cb func()) { cb() })
				update(f, ca.large(), func(cb func()) { cb() })
				ca.check(t, f)
				formats = append(formats, f)
			}

			require.Less(t, int64(heapAlloc())-int64(before), int64(1024*1024))
			runtime.KeepAlive(formats)
		})
	}
}

func TestUnitRemuxerAV1SequenceHeader(t *testing.T) {
	f := &format.AV1{}
	remux := newUnitRemuxer(f)

	tu := unit.PayloadAV1{{0x0A, 1, 2}, {0x32, 3}}
	out := remux(f, tu).(unit.PayloadAV1)
	require.Equal(t, tu, out)
	require.NotSame(t, &tu[0][0], &out[0][0])

	large := make([]byte, maxParameterSetSize+1)
	large[0] = 0x0A
	require.Equal(t, unit.PayloadAV1{{0x32, 3}}, remux(f, unit.PayloadAV1{large, {0x32, 3}}))
}
