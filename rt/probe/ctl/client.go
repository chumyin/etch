package ctl

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"strings"
)

// Client sends live commands or consumes NDJSON streams from a probe ctl Server.
type Client struct {
	conn net.Conn
	rd   *bufio.Scanner
}

// Dial connects to a local ctl Server at addr ("unix:///...", "/path.sock", or "127.0.0.1:PORT").
func Dial(addr string) (*Client, error) {
	network, target, err := parseLocalAddr(addr)
	if err != nil {
		return nil, err
	}
	conn, err := net.Dial(network, target)
	if err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 4096), 8*1024*1024)
	return &Client{conn: conn, rd: sc}, nil
}

// Close closes the underlying local connection.
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// Command sends one line command and decodes the single-line JSON Response.
func (c *Client) Command(line string) (Response, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return Response{}, fmt.Errorf("ctl: empty command")
	}
	if _, err := fmt.Fprintln(c.conn, line); err != nil {
		return Response{}, err
	}
	return c.ReadNext()
}

// StartStream writes a stream command without closing; read events via ReadNext().
func (c *Client) StartStream(intervalMs int, sinceSeq uint64) error {
	_, err := fmt.Fprintf(c.conn, "stream %d %d\n", intervalMs, sinceSeq)
	return err
}

// ReadNext reads and unmarshals the next JSON Response line from c.
func (c *Client) ReadNext() (Response, error) {
	if !c.rd.Scan() {
		if err := c.rd.Err(); err != nil {
			return Response{}, err
		}
		return Response{}, fmt.Errorf("ctl: connection closed")
	}
	var resp Response
	if err := json.Unmarshal(c.rd.Bytes(), &resp); err != nil {
		return Response{}, err
	}
	return resp, nil
}
