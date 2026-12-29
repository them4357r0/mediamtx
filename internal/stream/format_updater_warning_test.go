package stream

import (
	"fmt"
	"testing"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/logger"
	"github.com/bluenviron/mediamtx/internal/unit"
)

type warningRecorder []string

func (r *warningRecorder) Log(level logger.Level, format string, args ...any) {
	if level == logger.Warn {
		*r = append(*r, fmt.Sprintf(format, args...))
	}
}

func TestOversizedParameterSetWarning(t *testing.T) {
	desc := &description.Session{Medias: []*description.Media{{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{&format.H264{PayloadTyp: 96, PacketizationMode: 1}},
	}}}

	var warnings warningRecorder
	strm := &Stream{
		OrigDesc:          desc,
		WriteQueueSize:    512,
		RTPMaxPayloadSize: 1450,
		Parent:            &warnings,
	}
	require.NoError(t, strm.Initialize())
	defer strm.Close()

	subStream := &SubStream{Stream: strm}
	require.NoError(t, subStream.Initialize())

	write := func(nalu []byte) {
		subStream.WriteUnit(desc.Medias[0], desc.Medias[0].Formats[0], &unit.Unit{
			Payload: unit.PayloadH264{nalu},
		})
	}

	large := make([]byte, maxParameterSetSize+1)
	large[0] = 0x67

	write([]byte{0x67, 1})
	require.Empty(t, warnings)

	// one warning per track
	for range 3 {
		write(large)
	}
	require.Equal(t, warningRecorder{"ignoring H264 parameters larger than 16384 bytes"}, warnings)
}
