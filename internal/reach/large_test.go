package reach

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

func TestReadLargeAnswer(t *testing.T) {
	all := bytes.Repeat([]byte("0123456789abcdef"), (3*smallBody+4096)/16)
	r := &Request{Large: func() bool { return true }}
	for _, size := range []int{0, 5, smallBody - 1, smallBody, smallBody + 1, 2 * smallBody, len(all)} {
		for name, body := range map[string]io.Reader{"plain": bytes.NewReader(all[:size]), "halves": iotest.HalfReader(bytes.NewReader(all[:size])), "end with data": iotest.DataErrReader(bytes.NewReader(all[:size]))} {
			if got, err := r.readAll(body, 8*smallBody); err != nil || !bytes.Equal(got, all[:size]) {
				t.Errorf("%s, %d bytes: got %d, %v", name, size, len(got), err)
			}
		}
	}
	if got, err := r.readAll(bytes.NewReader(all), 2*smallBody+7); err != nil || len(got) != 2*smallBody+7 {
		t.Errorf("limit: %d, %v", len(got), err)
	}
	for _, size := range []int{10, smallBody, smallBody + 10, 2 * smallBody} {
		cut := io.MultiReader(bytes.NewReader(all[:size]), iotest.ErrReader(io.ErrUnexpectedEOF))
		if _, err := r.readAll(cut, 8*smallBody); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("an answer cut off after %d bytes counts as whole: %v", size, err)
		}
	}
	r.Large = func() bool { return false }
	if _, err := r.readAll(bytes.NewReader(all), 8*smallBody); !errors.Is(err, ErrBusy) {
		t.Errorf("no room: %v", err)
	}
}
