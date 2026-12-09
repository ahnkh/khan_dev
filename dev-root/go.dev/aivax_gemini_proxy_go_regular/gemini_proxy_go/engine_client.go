package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"time"
)

type EngineClient struct {
	Socket   string
	Timeout  time.Duration
	MaxFrame uint32
}

func (e *EngineClient) Call(req map[string]any, payload []byte) (map[string]any, error) {
	req["payload"] = map[string]string{"raw_b64": base64.StdEncoding.EncodeToString(payload)}
	frame, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if len(frame) == 0 || uint64(len(frame)) > uint64(e.MaxFrame) {
		return nil, fmt.Errorf("invalid request frame size: %d", len(frame))
	}
	conn, err := net.DialTimeout("unix", e.Socket, e.Timeout)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(e.Timeout))
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(frame)))
	if _, err = conn.Write(hdr[:]); err != nil {
		return nil, err
	}
	if _, err = conn.Write(frame); err != nil {
		return nil, err
	}
	if _, err = io.ReadFull(conn, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > e.MaxFrame {
		return nil, fmt.Errorf("invalid response frame size: %d", n)
	}
	buf := make([]byte, n)
	if _, err = io.ReadFull(conn, buf); err != nil {
		return nil, err
	}
	var result map[string]any
	if err = json.Unmarshal(buf, &result); err != nil {
		return nil, err
	}
	if result == nil {
		return nil, fmt.Errorf("AI Engine response is not an object")
	}
	return result, nil
}
