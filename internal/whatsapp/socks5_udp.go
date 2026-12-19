package whatsapp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const socks5HandshakeTimeout = 10 * time.Second

type socks5UDPFactory func(*net.UDPAddr) (net.PacketConn, error)

func newSOCKS5UDPFactory(rawURL string) (socks5UDPFactory, error) {
	proxyURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, errors.New("invalid proxy URL")
	}
	if (proxyURL.Scheme != "socks5" && proxyURL.Scheme != "socks5h") ||
		proxyURL.Hostname() == "" || proxyURL.Port() == "" ||
		(proxyURL.Path != "" && proxyURL.Path != "/") ||
		proxyURL.RawQuery != "" || proxyURL.Fragment != "" {
		return nil, errors.New("proxy URL must be socks5://host:port")
	}
	port, err := strconv.ParseUint(proxyURL.Port(), 10, 16)
	if err != nil || port == 0 {
		return nil, errors.New("proxy URL has an invalid port")
	}
	if proxyURL.User != nil {
		password, hasPassword := proxyURL.User.Password()
		if proxyURL.User.Username() == "" || !hasPassword {
			return nil, errors.New("proxy credentials require both username and password")
		}
		if len(proxyURL.User.Username()) > 255 || len(password) > 255 {
			return nil, errors.New("proxy username and password must be at most 255 bytes")
		}
	}

	return func(*net.UDPAddr) (net.PacketConn, error) {
		return openSOCKS5UDP(proxyURL)
	}, nil
}

func openSOCKS5UDP(proxyURL *url.URL) (net.PacketConn, error) {
	proxyAddr := net.JoinHostPort(proxyURL.Hostname(), proxyURL.Port())
	control, err := net.DialTimeout("tcp", proxyAddr, socks5HandshakeTimeout)
	if err != nil {
		return nil, fmt.Errorf("connect to SOCKS5 proxy: %w", err)
	}
	fail := func(err error) (net.PacketConn, error) {
		_ = control.Close()
		return nil, err
	}
	if err := control.SetDeadline(time.Now().Add(socks5HandshakeTimeout)); err != nil {
		return fail(fmt.Errorf("set SOCKS5 handshake deadline: %w", err))
	}
	if err := negotiateSOCKS5(control, proxyURL.User); err != nil {
		return fail(err)
	}

	udpConn, err := net.ListenPacket("udp", "0.0.0.0:0")
	if err != nil {
		return fail(fmt.Errorf("open UDP socket for SOCKS5: %w", err))
	}
	failWithUDP := func(err error) (net.PacketConn, error) {
		_ = udpConn.Close()
		_ = control.Close()
		return nil, err
	}

	request := []byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}
	if err := writeAll(control, request); err != nil {
		return failWithUDP(fmt.Errorf("request SOCKS5 UDP association: %w", err))
	}
	relayAddr, err := readSOCKS5UDPAssociateReply(control, proxyURL.Hostname())
	if err != nil {
		return failWithUDP(err)
	}
	if err := control.SetDeadline(time.Time{}); err != nil {
		return failWithUDP(fmt.Errorf("clear SOCKS5 handshake deadline: %w", err))
	}

	return &socks5UDPConn{udp: udpConn, control: control, relay: relayAddr}, nil
}

func negotiateSOCKS5(control net.Conn, credentials *url.Userinfo) error {
	method := byte(0)
	if credentials != nil {
		method = 2
	}
	if err := writeAll(control, []byte{5, 1, method}); err != nil {
		return fmt.Errorf("send SOCKS5 greeting: %w", err)
	}
	var selected [2]byte
	if _, err := io.ReadFull(control, selected[:]); err != nil {
		return fmt.Errorf("read SOCKS5 greeting: %w", err)
	}
	if selected[0] != 5 || selected[1] != method {
		return errors.New("SOCKS5 proxy rejected the requested authentication method")
	}
	if credentials == nil {
		return nil
	}

	password, _ := credentials.Password()
	username := credentials.Username()
	auth := make([]byte, 0, 3+len(username)+len(password))
	auth = append(auth, 1, byte(len(username)))
	auth = append(auth, username...)
	auth = append(auth, byte(len(password)))
	auth = append(auth, password...)
	if err := writeAll(control, auth); err != nil {
		return fmt.Errorf("send SOCKS5 credentials: %w", err)
	}
	var authReply [2]byte
	if _, err := io.ReadFull(control, authReply[:]); err != nil {
		return fmt.Errorf("read SOCKS5 authentication reply: %w", err)
	}
	if authReply[0] != 1 || authReply[1] != 0 {
		return errors.New("SOCKS5 proxy authentication failed")
	}
	return nil
}

func readSOCKS5UDPAssociateReply(control net.Conn, proxyHost string) (*net.UDPAddr, error) {
	var header [4]byte
	if _, err := io.ReadFull(control, header[:]); err != nil {
		return nil, fmt.Errorf("read SOCKS5 UDP association reply: %w", err)
	}
	if header[0] != 5 || header[2] != 0 {
		return nil, errors.New("invalid SOCKS5 UDP association reply")
	}
	if header[1] != 0 {
		return nil, fmt.Errorf("SOCKS5 UDP association failed with reply code %d", header[1])
	}

	host, port, err := readSOCKS5Address(control, header[3])
	if err != nil {
		return nil, fmt.Errorf("read SOCKS5 UDP relay address: %w", err)
	}
	if host == "" || net.ParseIP(host).IsUnspecified() {
		host = proxyHost
	}
	if port == 0 {
		return nil, errors.New("SOCKS5 proxy returned an invalid UDP relay port")
	}
	relayAddr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, strconv.Itoa(int(port))))
	if err != nil {
		return nil, fmt.Errorf("resolve SOCKS5 UDP relay address: %w", err)
	}
	return relayAddr, nil
}

func readSOCKS5Address(r io.Reader, atyp byte) (string, uint16, error) {
	var host string
	switch atyp {
	case 1:
		var raw [4]byte
		if _, err := io.ReadFull(r, raw[:]); err != nil {
			return "", 0, err
		}
		host = net.IP(raw[:]).String()
	case 3:
		var size [1]byte
		if _, err := io.ReadFull(r, size[:]); err != nil {
			return "", 0, err
		}
		raw := make([]byte, int(size[0]))
		if _, err := io.ReadFull(r, raw); err != nil {
			return "", 0, err
		}
		host = string(raw)
	case 4:
		var raw [16]byte
		if _, err := io.ReadFull(r, raw[:]); err != nil {
			return "", 0, err
		}
		host = net.IP(raw[:]).String()
	default:
		return "", 0, fmt.Errorf("unsupported SOCKS5 address type %d", atyp)
	}

	var rawPort [2]byte
	if _, err := io.ReadFull(r, rawPort[:]); err != nil {
		return "", 0, err
	}
	return host, binary.BigEndian.Uint16(rawPort[:]), nil
}

func writeSOCKS5Address(dst []byte, addr net.Addr) ([]byte, error) {
	var host string
	var port uint16
	switch a := addr.(type) {
	case *net.UDPAddr:
		if len(a.IP) == 0 || a.Zone != "" {
			return nil, errors.New("invalid UDP destination address")
		}
		host = a.IP.String()
		if a.Port <= 0 || a.Port > 65535 {
			return nil, errors.New("invalid UDP destination port")
		}
		port = uint16(a.Port)
	case *net.TCPAddr:
		if len(a.IP) == 0 || a.Zone != "" {
			return nil, errors.New("invalid TCP destination address")
		}
		host = a.IP.String()
		if a.Port <= 0 || a.Port > 65535 {
			return nil, errors.New("invalid TCP destination port")
		}
		port = uint16(a.Port)
	default:
		if addr == nil {
			return nil, errors.New("invalid SOCKS5 destination")
		}
		hostPort := strings.TrimSpace(addr.String())
		var portText string
		var splitErr error
		host, portText, splitErr = net.SplitHostPort(hostPort)
		if splitErr != nil {
			return nil, fmt.Errorf("invalid SOCKS5 destination: %w", splitErr)
		}
		portValue, parseErr := strconv.ParseUint(portText, 10, 16)
		if parseErr != nil {
			return nil, fmt.Errorf("invalid SOCKS5 destination port: %w", parseErr)
		}
		if portValue == 0 {
			return nil, errors.New("invalid SOCKS5 destination port")
		}
		port = uint16(portValue)
	}

	ip := net.ParseIP(host)
	switch {
	case ip != nil && ip.To4() != nil:
		dst = append(dst, 1)
		dst = append(dst, ip.To4()...)
	case ip != nil:
		dst = append(dst, 4)
		dst = append(dst, ip.To16()...)
	default:
		if len(host) == 0 || len(host) > 255 {
			return nil, errors.New("invalid SOCKS5 destination host")
		}
		dst = append(dst, 3, byte(len(host)))
		dst = append(dst, host...)
	}
	dst = append(dst, byte(port>>8), byte(port))
	return dst, nil
}

func decodeSOCKS5Datagram(packet []byte) (net.Addr, []byte, error) {
	if len(packet) < 4 || packet[0] != 0 || packet[1] != 0 {
		return nil, nil, errors.New("invalid SOCKS5 UDP datagram header")
	}
	if packet[2] != 0 {
		return nil, nil, errors.New("fragmented SOCKS5 UDP datagrams are unsupported")
	}
	reader := bytes.NewReader(packet[4:])
	host, port, err := readSOCKS5Address(reader, packet[3])
	if err != nil {
		return nil, nil, fmt.Errorf("decode SOCKS5 UDP source address: %w", err)
	}
	addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, strconv.Itoa(int(port))))
	if err != nil {
		return nil, nil, fmt.Errorf("resolve SOCKS5 UDP source address: %w", err)
	}
	addressLength := len(packet[4:]) - reader.Len()
	return addr, packet[4+addressLength:], nil
}

func encodeSOCKS5Datagram(payload []byte, addr net.Addr) ([]byte, error) {
	header := []byte{0, 0, 0}
	header, err := writeSOCKS5Address(header, addr)
	if err != nil {
		return nil, err
	}
	if len(header)+len(payload) > 65507 {
		return nil, errors.New("SOCKS5 UDP datagram exceeds the maximum size")
	}
	return append(header, payload...), nil
}

type socks5UDPConn struct {
	udp     net.PacketConn
	control net.Conn
	relay   *net.UDPAddr

	closeOnce sync.Once
	closeErr  error
}

func (c *socks5UDPConn) ReadFrom(p []byte) (int, net.Addr, error) {
	packet := make([]byte, 65535)
	n, _, err := c.udp.ReadFrom(packet)
	if err != nil {
		return 0, nil, err
	}
	addr, payload, err := decodeSOCKS5Datagram(packet[:n])
	if err != nil {
		return 0, nil, err
	}
	if len(payload) > len(p) {
		copy(p, payload)
		return len(p), addr, io.ErrShortBuffer
	}
	return copy(p, payload), addr, nil
}

func (c *socks5UDPConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	packet, err := encodeSOCKS5Datagram(p, addr)
	if err != nil {
		return 0, err
	}
	n, err := c.udp.WriteTo(packet, c.relay)
	if err != nil {
		return 0, err
	}
	if n != len(packet) {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

func (c *socks5UDPConn) Close() error {
	c.closeOnce.Do(func() {
		if err := c.udp.Close(); err != nil {
			c.closeErr = err
		}
		if err := c.control.Close(); err != nil && c.closeErr == nil {
			c.closeErr = err
		}
	})
	return c.closeErr
}

func (c *socks5UDPConn) LocalAddr() net.Addr {
	return c.udp.LocalAddr()
}

func (c *socks5UDPConn) SetDeadline(t time.Time) error {
	return c.udp.SetDeadline(t)
}

func (c *socks5UDPConn) SetReadDeadline(t time.Time) error {
	return c.udp.SetReadDeadline(t)
}

func (c *socks5UDPConn) SetWriteDeadline(t time.Time) error {
	return c.udp.SetWriteDeadline(t)
}

func writeAll(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}
