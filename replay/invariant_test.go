package replay_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/scotthaleen/go-toolbelt/replay"
)

func FuzzRecordedBytes(f *testing.F) {
	f.Add([]byte("hello"))
	f.Add([]byte{0, 255})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			t.Skip()
		}
		r := replay.NewRecorder()
		ctx := replay.WithExecution(t.Context(), "first")
		_, err := replay.Record(ctx, r, "echo", data, func(_ context.Context, b []byte) ([]byte, error) { return b, nil })
		if err != nil {
			t.Fatal(err)
		}
		recording := roundTrip(t, r.Recording())
		p := replay.NewPlayer(recording)
		got, err := replay.Replay[[]byte](ctx, p, "echo", data)
		if err != nil || !bytes.Equal(got, data) || p.Verify() != nil {
			t.Fatal("round trip failed", err)
		}
		p = replay.NewPlayer(recording)
		if _, err := replay.Replay[[]byte](ctx, p, "echo", append(bytes.Clone(data), 0)); !errors.Is(err, replay.ErrDiverged) || p.Verify() == nil {
			t.Fatal("missed drift")
		}
	})
}
