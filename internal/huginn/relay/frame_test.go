package relay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"originos/internal/huginn"
)

type shortWriter struct {
	bytes.Buffer
}

func (w *shortWriter) Write(data []byte) (int, error) {
	return w.Buffer.Write(data[:min(len(data), 3)])
}

type shortReader struct {
	io.Reader
}

func (r shortReader) Read(data []byte) (int, error) {
	return r.Reader.Read(data[:min(len(data), 2)])
}

func TestFrameLayoutAndFragmentation(t *testing.T) {
	data := []byte(`{"mode":"hugr","prompt":"Find the release note."}`)
	var wire shortWriter
	if err := writeFrame(&wire, requestFrame, data); err != nil {
		t.Fatal(err)
	}
	header := append([]byte{1, 1}, binary.BigEndian.AppendUint32(nil, uint32(len(data)))...)
	if !bytes.Equal(wire.Bytes(), append(header, data...)) {
		t.Fatalf("unexpected encoded frame: %x", wire.Bytes())
	}
	kind, got, err := readFrame(shortReader{&wire})
	if err != nil || kind != requestFrame || !bytes.Equal(got, data) {
		t.Fatalf("fragmented decode: kind=%d data=%s err=%v", kind, got, err)
	}
	if err := writeFrame(&wire, quotaFrame, nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(wire.Bytes(), []byte{1, 4, 0, 0, 0, 0}) {
		t.Fatalf("unexpected error frame: %x", wire.Bytes())
	}
}

func TestInvalidFrameSizesAndVersion(t *testing.T) {
	for _, tc := range []struct {
		version byte
		kind    frameKind
		size    uint32
	}{
		{2, requestFrame, 1},
		{Version, 99, 0},
		{Version, requestFrame, 0},
		{Version, requestFrame, MaxRequestFrame + 1},
		{Version, resultFrame, huginn.MaxReplyBytes + 1},
		{Version, quotaFrame, 1},
	} {
		// With no body available, ErrProtocol means the header was rejected
		// before any attempt to read or allocate the declared payload.
		header := binary.BigEndian.AppendUint32([]byte{tc.version, byte(tc.kind)}, tc.size)
		if _, _, err := readFrame(bytes.NewReader(header)); !errors.Is(err, ErrProtocol) {
			t.Errorf("bad header %x: %v", header, err)
		}
	}
	if _, _, err := readFrame(bytes.NewReader([]byte{1, 1, 0, 0, 0, 3, 'a'})); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated payload: %v", err)
	}
	if err := writeFrame(io.Discard, quotaFrame, []byte("unexpected text")); !errors.Is(err, ErrProtocol) {
		t.Fatalf("unexpected error-body result: %v", err)
	}
}
