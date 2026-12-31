package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	maxBitPoints  = 3584
	maxWordPoints = 960
)

// EndCodeError: PLC answered with a non-zero end code.
type EndCodeError uint16

func (e EndCodeError) Error() string { return fmt.Sprintf("PLC 回應錯誤碼 %04XH", uint16(e)) }

type Client struct {
	mu    sync.Mutex
	conn  net.Conn
	Proto string
	Addr  string
}

func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeLocked()
}

func (c *Client) closeLocked() {
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}

func buildFrame(cmd, sub uint16, data []byte) []byte {
	f := []byte{0x50, 0x00, 0x00, 0xFF, 0xFF, 0x03, 0x00, 0, 0, 0x04, 0x00, 0, 0, 0, 0}
	binary.LittleEndian.PutUint16(f[7:], uint16(6+len(data)))
	binary.LittleEndian.PutUint16(f[11:], cmd)
	binary.LittleEndian.PutUint16(f[13:], sub)
	return append(f, data...)
}

func (c *Client) doLocked(cmd, sub uint16, data []byte) ([]byte, error) {
	if c.conn == nil {
		conn, err := net.DialTimeout(c.Proto, c.Addr, 1500*time.Millisecond)
		if err != nil {
			return nil, err
		}
		c.conn = conn
	}
	c.conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))
	resp, err := c.exchange(buildFrame(cmd, sub, data))
	var ec EndCodeError
	if err != nil && !errors.As(err, &ec) {
		c.closeLocked()
	}
	return resp, err
}

func (c *Client) exchange(req []byte) ([]byte, error) {
	if _, err := c.conn.Write(req); err != nil {
		return nil, err
	}
	var head [9]byte
	var body []byte
	if c.Proto == "udp" {
		buf := make([]byte, 4096)
		n, err := c.conn.Read(buf)
		if err != nil {
			return nil, err
		}
		if n < 11 {
			return nil, errors.New("回應長度不足")
		}
		copy(head[:], buf)
		body = buf[9:n]
	} else {
		if _, err := io.ReadFull(c.conn, head[:]); err != nil {
			return nil, err
		}
		l := int(binary.LittleEndian.Uint16(head[7:]))
		if l < 2 || l > 4096 {
			return nil, errors.New("回應長度不正確")
		}
		body = make([]byte, l)
		if _, err := io.ReadFull(c.conn, body); err != nil {
			return nil, err
		}
	}
	if head[0] != 0xD0 || head[1] != 0 {
		return nil, errors.New("回應不是 3E 二進位格式（請確認通訊資料代碼設定為二進位）")
	}
	if len(body) != int(binary.LittleEndian.Uint16(head[7:])) {
		return nil, errors.New("回應長度不符")
	}
	if ec := binary.LittleEndian.Uint16(body); ec != 0 {
		return nil, EndCodeError(ec)
	}
	return body[2:], nil
}

func devSpec(code byte, num, points int) []byte {
	return []byte{byte(num), byte(num >> 8), byte(num >> 16), code, byte(points), byte(points >> 8)}
}

func (c *Client) readBitsLocked(code byte, num, n int) ([]bool, error) {
	b, err := c.doLocked(0x0401, 1, devSpec(code, num, n))
	if err != nil {
		return nil, err
	}
	if len(b) != (n+1)/2 {
		return nil, errors.New("回應資料長度不符")
	}
	out := make([]bool, n)
	for i := range out {
		if i%2 == 0 {
			out[i] = b[i/2]&0x10 != 0
		} else {
			out[i] = b[i/2]&0x01 != 0
		}
	}
	return out, nil
}

func (c *Client) readWordsLocked(code byte, num, n int) ([]uint16, error) {
	b, err := c.doLocked(0x0401, 0, devSpec(code, num, n))
	if err != nil {
		return nil, err
	}
	if len(b) != n*2 {
		return nil, errors.New("回應資料長度不符")
	}
	out := make([]uint16, n)
	for i := range out {
		out[i] = binary.LittleEndian.Uint16(b[i*2:])
	}
	return out, nil
}

func (c *Client) ReadBits(code byte, num, n int) ([]bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.readBitsLocked(code, num, n)
}

func (c *Client) ReadWords(code byte, num, n int) ([]uint16, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.readWordsLocked(code, num, n)
}

func (c *Client) WriteBit(code byte, num int, v bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := byte(0)
	if v {
		d = 0x10
	}
	_, err := c.doLocked(0x1401, 1, append(devSpec(code, num, 1), d))
	return err
}

func (c *Client) writeWordsLocked(code byte, num int, w []uint16) error {
	d := devSpec(code, num, len(w))
	for _, v := range w {
		d = append(d, byte(v), byte(v>>8))
	}
	_, err := c.doLocked(0x1401, 0, d)
	return err
}

func (c *Client) WriteWords(code byte, num int, w []uint16) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writeWordsLocked(code, num, w)
}

// WriteWordBit changes one bit of a word (read-modify-write; SLMP has no word-bit write).
func (c *Client) WriteWordBit(code byte, num, bit int, v bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	w, err := c.readWordsLocked(code, num, 1)
	if err != nil {
		return err
	}
	x := w[0]
	if v {
		x |= 1 << bit
	} else {
		x &^= 1 << bit
	}
	return c.writeWordsLocked(code, num, []uint16{x})
}
