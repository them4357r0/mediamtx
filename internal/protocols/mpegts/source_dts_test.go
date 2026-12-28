package mpegts

import (
	"bufio"
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	mcmpegts "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"
	tscodecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts/codecs"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/stream"
	"github.com/bluenviron/mediamtx/internal/test"
	"github.com/bluenviron/mediamtx/internal/unit"
)

var (
	// 1920x1088, High profile, frame_mbs_only_flag = 0
	testInterlacedSPS = []byte{
		0x67, 0x64, 0x00, 0x28, 0xac, 0xd9, 0x40, 0x78, 0x04, 0x4f, 0xde, 0x02, 0x20, 0x00, 0x00, 0x03, 0x00, 0x20, 0x00, 0x00, 0x06, 0x4c, 0x4c, 0x00, 0x05, 0xb8, 0xd8, 0x00, 0x0b, 0x71, 0xbc, 0x92, 0x60, 0x1f, 0x16, 0x2d, 0x96,
	}
	// 1920x1080, progressive
	testProgressiveSPS = rtSPS
)

func TestSourceDTSOffset(t *testing.T) {
	for _, ca := range []struct {
		name     string
		pts, dts int64
		offset   int64
		ok       bool
	}{
		{"no reordering", 90000, 90000, 0, true},
		{"reordering", 97200, 90000, 7200, true},
		{"33-bit wrap", 1000, 1<<33 - 2600, 3600, true},
		{"dts after pts", 90000, 93600, 0, false},
		{"too far", 2000000, 0, 0, false},
	} {
		t.Run(ca.name, func(t *testing.T) {
			offset, ok := sourceDTSOffset(ca.pts, ca.dts)
			require.Equal(t, ca.ok, ok)
			require.Equal(t, ca.offset, offset)
		})
	}
}

func h264Unit(pts int64, offset int64, hasDTS bool, au ...[]byte) *unit.Unit {
	return &unit.Unit{PTS: pts, PTSDTSOffset: offset, HasDTS: hasDTS, Payload: unit.PayloadH264(au)}
}

func TestH264DTSInterlaced(t *testing.T) {
	d := &h264DTS{}

	// field pictures in decoding order: I, P, then two B fields shown before the P field
	for i, v := range [][3]int64{
		{3600, 3600, 0}, {14400, 9000, 5400}, {7200, 0, 7200}, {9000, 0, 9000},
	} {
		au := [][]byte{{0x41, 0x9a}}
		if i == 0 {
			au = [][]byte{testInterlacedSPS, {0x65, 0x88}}
		}
		dts, err := d.process(h264Unit(v[0], v[1], true, au...))
		require.NoError(t, err)
		require.Equal(t, v[2], dts)
	}

	// a source DTS that goes backwards is replaced by the previous one
	dts, err := d.process(h264Unit(18000, 18000, true, []byte{0x41, 0x9a}))
	require.NoError(t, err)
	require.Equal(t, int64(9000), dts)

	dts, err = d.process(h264Unit(18000, 0, true, []byte{0x41, 0x9a}))
	require.NoError(t, err)
	require.Equal(t, int64(18000), dts)

	_, err = d.process(h264Unit(7200, 0, true, []byte{0x41, 0x9a}))
	require.EqualError(t, err, "DTS is not monotonically increasing, was 18000, now is 7200")
}

func TestH264DTSInterlacedWithoutSourceDTS(t *testing.T) {
	// as before: DTS = PTS
	d := &h264DTS{}
	dts, err := d.process(h264Unit(90000, 45000, false, testInterlacedSPS, []byte{0x65, 0x88}))
	require.NoError(t, err)
	require.Equal(t, int64(90000), dts)
}

// one unusable source DTS on a P picture does not close the reader at the following B picture.
func TestH264DTSOneUnusableDTS(t *testing.T) {
	for _, ca := range []struct {
		name   string
		offset int64
		has    bool
	}{
		{"backwards", 18000, true},
		{"rejected", 0, false},
	} {
		t.Run(ca.name, func(t *testing.T) {
			d := &h264DTS{}
			_, err := d.process(h264Unit(3600, 3600, true, testInterlacedSPS, []byte{0x65, 0x88}))
			require.NoError(t, err)
			_, err = d.process(h264Unit(10800, 7200, true, []byte{0x41, 0x9a}))
			require.NoError(t, err)

			// P picture with an unusable DTS
			dts, err := d.process(h264Unit(21600, ca.offset, ca.has, []byte{0x41, 0x9a}))
			require.NoError(t, err)
			require.Equal(t, int64(3600), dts)

			// B picture presented before it
			dts, err = d.process(h264Unit(14400, 7200, true, []byte{0x41, 0x9a}))
			require.NoError(t, err)
			require.Equal(t, int64(7200), dts)
		})
	}
}

// DTS does not freeze when a publisher stops sending usable DTS.
func TestMonotonicDTSLongUnusableRun(t *testing.T) {
	m := &monotonicDTS{}
	_, err := m.process(h264Unit(3600, 3600, true))
	require.NoError(t, err)

	var prev int64
	for i := int64(2); i < 1000; i++ { // 40 seconds at 25 fps
		pts := i * 3600
		dts, err := m.process(h264Unit(pts, 0, false))
		require.NoError(t, err)
		require.GreaterOrEqual(t, dts, prev)
		require.LessOrEqual(t, pts-dts, int64(maxPTSDTSOffset))
		prev = dts
	}
	require.Greater(t, prev, int64(30*90000))
}

func TestH264DTSProgressiveUsesExtractor(t *testing.T) {
	d := &h264DTS{}
	_, err := d.process(h264Unit(90000, 45000, true, testProgressiveSPS, []byte{0x65, 0x88, 0x84, 0x00, 0x33, 0xff}))
	require.NoError(t, err)
	require.NotNil(t, d.extractor)
}

func TestH264DTSInterlacedToProgressive(t *testing.T) {
	idr := []byte{0x65, 0x88, 0x84, 0x00, 0x33, 0xff}

	for _, ca := range []struct {
		name string
		pts  int64
		err  string
	}{
		{"forwards", 93600, ""},
		{"backwards", 45000, "DTS is not monotonically increasing, was 90000, now is 45000"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			d := &h264DTS{}
			_, err := d.process(h264Unit(90000, 0, true, testInterlacedSPS, idr))
			require.NoError(t, err)

			dts, err := d.process(h264Unit(ca.pts, 0, true, testProgressiveSPS, idr))
			if ca.err != "" {
				require.EqualError(t, err, ca.err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, ca.pts, dts)
		})
	}
}

// streams with reordered pictures keep PTS, DTS and frame order through ToStream and FromStream.
func TestSourceDTSRoundTrip(t *testing.T) {
	// {PTS, DTS} in decoding order: I, P, B, B, P
	in := [][2]int64{{93600, 90000}, {104400, 93600}, {97200, 97200}, {100800, 100800}, {115200, 104400}}

	for _, codec := range []tscodecs.Codec{&tscodecs.H264{}, &tscodecs.MPEG1Video{}} {
		t.Run(fmt.Sprintf("%T", codec), func(t *testing.T) {
			track := &mcmpegts.Track{Codec: codec}
			var src bytes.Buffer
			w := &mcmpegts.Writer{W: &src, Tracks: []*mcmpegts.Track{track}}
			require.NoError(t, w.Initialize())

			for i, v := range in {
				if _, ok := codec.(*tscodecs.H264); ok {
					au := [][]byte{{0x41, 0x9a, byte(i)}}
					if i == 0 {
						au = [][]byte{testInterlacedSPS, {0x68, 0xce, 0x3c, 0x80}, {0x65, 0x88, byte(i)}}
					}
					require.NoError(t, w.WriteH264(track, v[0], v[1], au))
				} else {
					require.NoError(t, w.WriteMPEG1Video2(track, v[0], v[1], []byte{0, 0, 1, 0, 0, 0x0f, 0xff, 0xf8, 0, 0, 1, 1, 0x12, byte(i + 1)}))
				}
			}

			r := &EnhancedReader{R: bytes.NewReader(src.Bytes())}
			require.NoError(t, r.Initialize())

			var subStream *stream.SubStream
			medias, err := ToStream(r, &subStream, test.NilLogger)
			require.NoError(t, err)

			desc := &description.Session{Medias: medias}
			strm := &stream.Stream{OrigDesc: desc, WriteQueueSize: 512, RTPMaxPayloadSize: 1450}
			require.NoError(t, strm.Initialize())
			defer strm.Close()

			subStream = &stream.SubStream{Stream: strm}
			require.NoError(t, subStream.Initialize())

			out := &lockedBuffer{}
			bw := bufio.NewWriter(out)
			sr := &stream.Reader{Parent: test.NilLogger}
			require.NoError(t, FromStream(desc, sr, bw, stubConn{}, time.Second))
			strm.AddReader(sr)

			for r.Read() == nil {
			}

			time.Sleep(200 * time.Millisecond)

			select {
			case err = <-sr.Error():
				t.Fatal(err)
			default:
				strm.RemoveReader(sr)
			}

			rr := &mcmpegts.Reader{R: bytes.NewReader(out.bytes())}
			require.NoError(t, rr.Initialize())

			var got [][2]int64
			if _, ok := codec.(*tscodecs.H264); ok {
				rr.OnDataH264(rr.Tracks()[0], func(pts int64, dts int64, _ [][]byte) error {
					got = append(got, [2]int64{pts, dts})
					return nil
				})
			} else {
				rr.OnDataMPEG1Video2(rr.Tracks()[0], func(pts int64, dts int64, _ []byte) error {
					got = append(got, [2]int64{pts, dts})
					return nil
				})
			}

			for rr.Read() == nil {
			}

			// the writer shifts nothing: timestamps are relative to the first one
			require.GreaterOrEqual(t, len(got), len(in)-1)
			for i, v := range got {
				require.Equal(t, (in[i][0]-in[0][0])&(1<<33-1), v[0])
				require.Equal(t, (in[i][1]-in[0][0])&(1<<33-1), v[1])
			}
		})
	}
}
