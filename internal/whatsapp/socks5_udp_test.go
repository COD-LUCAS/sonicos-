package whatsapp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestSOCKS5UDPAssociationRoundTrip(t *testing.T) {
	tests := []struct {
		name       string
		userInfo   string
		wantMethod byte
		wantUser   string
		wantPass   string
	}{
		{name: "without authentication", wantMethod: 0},
		{
			name:       "with username and password",
			userInfo:   "streamer:p%40ss",
			wantMethod: 2,
			wantUser:   "streamer",
			wantPass:   "p@ss",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proxyURL, proxyResult, stopProxy := startSOCKS5UDPTestProxy(t, tt.wantMethod, tt.wantUser, tt.wantPass)
			defer stopProxy()

			rawURL := "socks5://" + proxyURL
			if tt.userInfo != "" {
				rawURL = "socks5://" + tt.userInfo + "@" + proxyURL
			}
			factory, err := newSOCKS5UDPFactory(rawURL)
			if err != nil {
				t.Fatalf("newSOCKS5UDPFactory: %v", err)
			}
			conn, err := factory(&net.UDPAddr{IP: net.ParseIP("198.51.100.4"), Port: 3478})
			if err != nil {
				t.Fatalf("open SOCKS5 UDP association: %v", err)
			}
			defer conn.Close()

			if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatalf("set packet deadline: %v", err)
			}
			target := &net.UDPAddr{IP: net.ParseIP("198.51.100.4"), Port: 3478}
			message := []byte("dtls-record")
			if n, err := conn.WriteTo(message, target); err != nil || n != len(message) {
				t.Fatalf("WriteTo: n=%d err=%v", n, err)
			}
			got := make([]byte, 64)
			n, from, err := conn.ReadFrom(got)
			if err != nil {
				t.Fatalf("ReadFrom: %v", err)
			}
			if !bytes.Equal(got[:n], message) {
				t.Fatalf("ReadFrom payload = %q, want %q", got[:n], message)
			}
			if from.String() != target.String() {
				t.Fatalf("ReadFrom source = %s, want %s", from, target)
			}
			if err := <-proxyResult; err != nil {
				t.Fatalf("SOCKS5 proxy exchange: %v", err)
			}
		})
	}
}

func TestSOCKS5UDPFactoryRejectsInvalidURLs(t *testing.T) {
	for _, rawURL := range []string{
		"http://proxy.example.com:1080",
		"socks5://proxy.example.com",
		"socks5://user@proxy.example.com:1080",
		"socks5://proxy.example.com:0",
		"socks5://proxy.example.com:1080/path",
	} {
		t.Run(rawURL, func(t *testing.T) {
			if _, err := newSOCKS5UDPFactory(rawURL); err == nil {
				t.Fatal("expected invalid proxy URL to be rejected")
			}
		})
	}
}

func TestSOCKS5DatagramRejectsZeroDestinationPort(t *testing.T) {
	if _, err := encodeSOCKS5Datagram([]byte("payload"), &net.UDPAddr{
		IP:   net.ParseIP("198.51.100.4"),
		Port: 0,
	}); err == nil {
		t.Fatal("expected destination port 0 to be rejected")
	}
}

func startSOCKS5UDPTestProxy(t *testing.T, wantMethod byte, wantUser, wantPass string) (string, <-chan error, func()) {
	t.Helper()
	tcpListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for SOCKS5 control: %v", err)
	}
	udpRelay, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		tcpListener.Close()
		t.Fatalf("listen for SOCKS5 UDP relay: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		defer tcpListener.Close()
		defer udpRelay.Close()
		control, err := tcpListener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer control.Close()
		_ = control.SetDeadline(time.Now().Add(3 * time.Second))

		var greeting [2]byte
		if _, err := io.ReadFull(control, greeting[:]); err != nil {
			done <- err
			return
		}
		if greeting[0] != 5 || greeting[1] != 1 {
			done <- fmt.Errorf("unexpected greeting: %v", greeting)
			return
		}
		var offeredMethod [1]byte
		if _, err := io.ReadFull(control, offeredMethod[:]); err != nil {
			done <- err
			return
		}
		if offeredMethod[0] != wantMethod {
			done <- fmt.Errorf("offered auth method = %d, want %d", offeredMethod[0], wantMethod)
			return
		}
		if err := writeAll(control, []byte{5, wantMethod}); err != nil {
			done <- err
			return
		}

		if wantMethod == 2 {
			var authHeader [2]byte
			if _, err := io.ReadFull(control, authHeader[:]); err != nil {
				done <- err
				return
			}
			username := make([]byte, int(authHeader[1]))
			if _, err := io.ReadFull(control, username); err != nil {
				done <- err
				return
			}
			var passwordSize [1]byte
			if _, err := io.ReadFull(control, passwordSize[:]); err != nil {
				done <- err
				return
			}
			password := make([]byte, int(passwordSize[0]))
			if _, err := io.ReadFull(control, password); err != nil {
				done <- err
				return
			}
			if authHeader[0] != 1 || string(username) != wantUser || string(password) != wantPass {
				done <- fmt.Errorf("SOCKS5 credentials did not match")
				return
			}
			if err := writeAll(control, []byte{1, 0}); err != nil {
				done <- err
				return
			}
		}

		var requestHeader [4]byte
		if _, err := io.ReadFull(control, requestHeader[:]); err != nil {
			done <- err
			return
		}
		if requestHeader != [4]byte{5, 3, 0, 1} {
			done <- fmt.Errorf("unexpected UDP ASSOCIATE request: %v", requestHeader)
			return
		}
		var requestTail [6]byte
		if _, err := io.ReadFull(control, requestTail[:]); err != nil {
			done <- err
			return
		}
		relayAddr := udpRelay.LocalAddr().(*net.UDPAddr)
		reply := []byte{5, 0, 0, 1}
		reply = append(reply, relayAddr.IP.To4()...)
		var port [2]byte
		binary.BigEndian.PutUint16(port[:], uint16(relayAddr.Port))
		reply = append(reply, port[:]...)
		if err := writeAll(control, reply); err != nil {
			done <- err
			return
		}

		buffer := make([]byte, 65535)
		n, clientAddr, err := udpRelay.ReadFrom(buffer)
		if err != nil {
			done <- err
			return
		}
		target, payload, err := decodeSOCKS5Datagram(buffer[:n])
		if err != nil {
			done <- err
			return
		}
		response, err := encodeSOCKS5Datagram(payload, target)
		if err != nil {
			done <- err
			return
		}
		if _, err := udpRelay.WriteTo(response, clientAddr); err != nil {
			done <- err
			return
		}
		done <- nil
	}()

	host, portText, err := net.SplitHostPort(tcpListener.Addr().String())
	if err != nil {
		t.Fatalf("split SOCKS5 listener address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse SOCKS5 listener port: %v", err)
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), done, func() {
		_ = tcpListener.Close()
		_ = udpRelay.Close()
	}
}
