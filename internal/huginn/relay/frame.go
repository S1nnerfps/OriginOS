// Package relay carries Huginn provider requests over a trusted duplex stream.
package relay

import (
	"encoding/binary"
	"errors"
	"io"

	"originos/internal/huginn"
)

const (
	Version         byte = 1
	MaxRequestFrame      = 32 * 1024
	headerSize           = 6
)

var ErrProtocol = errors.New("invalid Huginn relay frame or payload")

type frameKind byte

const (
	requestFrame frameKind = iota + 1
	resultFrame
	unavailableFrame
	quotaFrame
	rejectedFrame
	timeoutFrame
	invalidFrame
)

func validFrameLength(kind frameKind, size uint32) bool {
	switch kind {
	case requestFrame:
		return size > 0 && size <= MaxRequestFrame
	case resultFrame:
		return size > 0 && size <= huginn.MaxReplyBytes
	case unavailableFrame, quotaFrame, rejectedFrame, timeoutFrame, invalidFrame:
		return size == 0
	default:
		return false
	}
}

func readFrame(reader io.Reader) (frameKind, []byte, error) {
	var header [headerSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return 0, nil, err
	}
	kind := frameKind(header[1])
	size := binary.BigEndian.Uint32(header[2:])
	if header[0] != Version || !validFrameLength(kind, size) {
		return 0, nil, ErrProtocol
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(reader, data); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}
	return kind, data, nil
}

func writeFrame(writer io.Writer, kind frameKind, data []byte) error {
	if len(data) > huginn.MaxReplyBytes || !validFrameLength(kind, uint32(len(data))) {
		return ErrProtocol
	}
	var header [headerSize]byte
	header[0], header[1] = Version, byte(kind)
	binary.BigEndian.PutUint32(header[2:], uint32(len(data)))
	if err := writeAll(writer, header[:]); err != nil {
		return err
	}
	return writeAll(writer, data)
}

func writeAll(writer io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := writer.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(data) {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
