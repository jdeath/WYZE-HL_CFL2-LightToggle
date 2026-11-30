package dtls

import (
	"context"
	"net"
	"os"
	"sync"
	"time"

	"github.com/pion/dtls/v3"
)

func NewDTLSClient(ctx context.Context, channel uint8, addr net.Addr, writeFn func([]byte, uint8) error, readChan chan []byte, psk []byte) (*dtls.Conn, error) {
	return dialDTLS(ctx, channel, addr, writeFn, readChan, psk, false)
}

// handshakeTimeout limits the DTLS handshake (ClientHello -> ServerHello/Finished).
// go2rtc's original value is 5s, and that is what this uses: a Wyze cam usually
// answers its handshake records in tens of ms, but when it is busy it can take
// seconds -- measured, lowering this to 2s turned ~50% of status reads into
// failures -- so it is left at 5s and only exposed here as a knob (SetHandshakeTimeout)
// in case a camera ever needs a different one. A camera that never answers costs
// this whole duration per attempt, which is why the caller also has a wall-clock
// budget (see hl.go / WYZ_TIMEOUT) so it reports `?` instead of hanging.
var handshakeTimeout = 5 * time.Second

func SetHandshakeTimeout(t time.Duration) {
	if t > 0 {
		handshakeTimeout = t
	}
}

func NewDTLSServer(ctx context.Context, channel uint8, addr net.Addr, writeFn func([]byte, uint8) error, readChan chan []byte, psk []byte) (*dtls.Conn, error) {
	return dialDTLS(ctx, channel, addr, writeFn, readChan, psk, true)
}

func dialDTLS(ctx context.Context, channel uint8, addr net.Addr, writeFn func([]byte, uint8) error, readChan chan []byte, psk []byte, isServer bool) (*dtls.Conn, error) {
	adapter := &channelAdapter{
		ctx:      ctx,
		channel:  channel,
		addr:     addr,
		writeFn:  writeFn,
		readChan: readChan,
	}

	var conn *dtls.Conn
	var err error

	if isServer {
		conn, err = dtls.Server(adapter, addr, buildDTLSConfig(psk, true))
	} else {
		conn, err = dtls.Client(adapter, addr, buildDTLSConfig(psk, false))
	}
	if err != nil {
		return nil, err
	}

	timeout := handshakeTimeout
	adapter.SetReadDeadline(time.Now().Add(timeout))
	hsCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if err := conn.HandshakeContext(hsCtx); err != nil {
		go conn.Close()
		return nil, err
	}

	adapter.SetReadDeadline(time.Time{})
	return conn, nil
}

func buildDTLSConfig(psk []byte, isServer bool) *dtls.Config {
	config := &dtls.Config{
		PSK: func(hint []byte) ([]byte, error) {
			return psk, nil
		},
		PSKIdentityHint:         []byte("AUTHPWD_admin"),
		InsecureSkipVerify:      true,
		InsecureSkipVerifyHello: true,
		MTU:                     1200,
		FlightInterval:          300 * time.Millisecond,
		ExtendedMasterSecret:    dtls.DisableExtendedMasterSecret,
	}

	if isServer {
		config.CipherSuites = []dtls.CipherSuiteID{dtls.TLS_PSK_WITH_AES_128_CBC_SHA256}
	} else {
		config.CustomCipherSuites = CustomCipherSuites
		// WYZ_SUITES set -> also offer standard TLS-PSK suites. This exists only to
		// answer one question (see README "Pure Python?"): the camera is talked to
		// with the IOTC suite 0xCCAC (ChaCha20-Poly1305), which no Python DTLS
		// stack implements (and Python's crypto backends have no Poly1305 either),
		// so a pure-Python client is only possible if the camera picks a standard
		// suite here. Leave the variable unset for normal use -- the offer list
		// should stay exactly what the Wyze app sends.
		if os.Getenv("WYZ_SUITES") != "" {
			config.CipherSuites = []dtls.CipherSuiteID{
				dtls.TLS_ECDHE_PSK_WITH_AES_128_CBC_SHA256,
				dtls.TLS_PSK_WITH_AES_128_CBC_SHA256,
			}
		}
	}

	return config
}

type channelAdapter struct {
	ctx          context.Context
	channel      uint8
	writeFn      func([]byte, uint8) error
	readChan     chan []byte
	addr         net.Addr
	mu           sync.Mutex
	readDeadline time.Time
}

func (a *channelAdapter) ReadFrom(p []byte) (n int, addr net.Addr, err error) {
	a.mu.Lock()
	deadline := a.readDeadline
	a.mu.Unlock()

	if !deadline.IsZero() {
		timeout := time.Until(deadline)
		if timeout <= 0 {
			return 0, nil, &timeoutError{}
		}

		timer := time.NewTimer(timeout)
		defer timer.Stop()

		select {
		case data := <-a.readChan:
			return copy(p, data), a.addr, nil
		case <-timer.C:
			return 0, nil, &timeoutError{}
		case <-a.ctx.Done():
			return 0, nil, net.ErrClosed
		}
	}

	select {
	case data := <-a.readChan:
		return copy(p, data), a.addr, nil
	case <-a.ctx.Done():
		return 0, nil, net.ErrClosed
	}
}

func (a *channelAdapter) WriteTo(p []byte, _ net.Addr) (int, error) {
	if err := a.writeFn(p, a.channel); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (a *channelAdapter) Close() error        { return nil }
func (a *channelAdapter) LocalAddr() net.Addr { return &net.UDPAddr{} }
func (a *channelAdapter) SetDeadline(t time.Time) error {
	a.mu.Lock()
	a.readDeadline = t
	a.mu.Unlock()
	return nil
}
func (a *channelAdapter) SetReadDeadline(t time.Time) error {
	a.mu.Lock()
	a.readDeadline = t
	a.mu.Unlock()
	return nil
}
func (a *channelAdapter) SetWriteDeadline(time.Time) error { return nil }

type timeoutError struct{}

func (e *timeoutError) Error() string   { return "i/o timeout" }
func (e *timeoutError) Timeout() bool   { return true }
func (e *timeoutError) Temporary() bool { return true }
