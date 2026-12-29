package stream

import (
	"testing"

	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/mediamtx/internal/unit"
)

func TestRTPEncoderSampleSize(t *testing.T) {
	for _, forma := range []format.Format{
		&format.LPCM{PayloadTyp: 96, BitDepth: 16, SampleRate: 48000, ChannelCount: 726},
		&format.G711{PayloadTyp: 96, SampleRate: 8000, ChannelCount: 1451},
	} {
		_, err := newRTPEncoder(forma, 1450, nil, nil)
		require.ErrorContains(t, err, "does not fit into a RTP packet")
	}

	for _, forma := range []format.Format{
		&format.LPCM{PayloadTyp: 96, BitDepth: 16, SampleRate: 48000, ChannelCount: 725},
		&format.G711{PayloadTyp: 96, SampleRate: 8000, ChannelCount: 1450},
	} {
		enc, err := newRTPEncoder(forma, 1450, nil, nil)
		require.NoError(t, err)

		var payload unit.Payload = unit.PayloadLPCM(make([]byte, 3000))
		if _, ok := forma.(*format.G711); ok {
			payload = unit.PayloadG711(make([]byte, 3000))
		}

		_, err = enc.encode(payload)
		require.NoError(t, err)
	}
}
