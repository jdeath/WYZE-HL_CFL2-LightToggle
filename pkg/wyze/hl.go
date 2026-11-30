package wyze

// Local additions (same package as client.go so we can reach c.conn).

import (
	"fmt"
	"strings"
	"time"

	"wyzefl/pkg/tutk"
)

type HLCmd struct {
	 ID      uint16
	 Payload []byte
	 Label   string
}

// PortFn is set by main.go (SetPortFn). Every successful dial hands back the
// ip:UDP-port it actually reached the camera on, which main.go caches in camera.conf.
// The cache matters because finding the port is expensive: the camera answers the
// LAN search only when probed sparsely (see lanEveryMS in pkg/tutk/dtls/conn_dtls.go),
// so it is looked up once and then reused, never rediscovered on every run.
var portFn func(ip string, port int)

func SetPortFn(fn func(ip string, port int)) {
	portFn = fn
}

func notePort(c *Client) {
	if portFn == nil || c == nil || c.conn == nil {
		return
	}
	a := c.conn.RemoteAddr()
	if a.Port > 0 {
		portFn(a.IP.String(), a.Port)
	}
}

// DialCached is Dial plus the port report.
func DialCached(rawURL string) (*Client, error) {
	c, err := Dial(rawURL)
	if c != nil {
		notePort(c)
	}
	return c, err
}

func RunHL(url string, cmdID uint16, payload []byte, timeoutSec int) ([]byte, error) {
	c, err := DialCached(url)
	if err != nil {
	 return nil, err
	}
	 ok := func(r []byte) bool {
		 id, _, good := tutk.ParseHL(r)
	  return good && id != 0
	}
	 var res []byte
	 res, err = c.conn.WriteAndWaitIOCtrl(tutk.HL(cmdID, payload), ok, time.Duration(timeoutSec)*time.Second)
	c.Close()
	if err != nil {
	 return nil, err
	}
	 return res, nil
}

func RunBatch(url string, list []HLCmd, perSec int, cb func(i int, res []byte, err error)) {
	c, err := DialCached(url)
	 if err != nil {
	  cb(-1, nil, err)
	  return
	}
	 ok := func(r []byte) bool {
		 _, _, good := tutk.ParseHL(r)
	  return good
	}
	 for i := range list {
	  item := list[i]
	  res, e := c.conn.WriteAndWaitIOCtrl(tutk.HL(item.ID, item.Payload), ok, time.Duration(perSec)*time.Second)
	 cb(i, res, e)
	 }
	 c.Close()
}

func RunHLRaw(url string, cmdID uint16, payload []byte, timeoutSec int) ([]byte, error) {
	// LAN DTLS is flaky (device drops some connects); retry the whole handshake.
	lastErr := error(nil)
	for t := 0; t < 10; t++ {
		c, err := Dial(url)
		if c == nil {
			lastErr = err
			fmt.Printf("[t%d] dial: %v\n", t, err)
			time.Sleep(time.Duration(1500*(t+1)) * time.Millisecond)
			continue
		}
		ok := func(r []byte) bool {
			return len(r) > 0
		}
		res, e := c.conn.WriteAndWaitIOCtrl(tutk.HL(cmdID, payload), ok, time.Duration(timeoutSec)*time.Second)
		c.Close()
		if res != nil {
			return res, nil
		}
		lastErr = e
		time.Sleep(time.Duration(1500*(t+1)) * time.Millisecond)
	}
	return nil, lastErr
}

func RunHLKAM(url string, cmdID uint16, payload []byte, timeoutSec int) ([]byte, error) {
	c, err := Dial(url)
	if err != nil {
		return nil, err
	}
	body := []byte{byte(cmdID), byte(cmdID >> 8), 2, 0, 0, 0, byte(len(payload)), 0, 0, 0}
	body = append(body, payload...)
	ok := func(r []byte) bool {
		return len(r) > 0
	}
	var res []byte
	res, err = c.conn.WriteAndWaitIOCtrl(tutk.HL(cmdID, body), ok, time.Duration(timeoutSec)*time.Second)
	c.Close()
	if err != nil {
		return nil, err
	}
	return res, nil
}

// Toggle the floodlight lamp: CMD 10790 setIntegratedFloodlightInfo,
// verified with CMD 10788 getIntegratedFloodlightInfo.
// Each attempt uses a fresh DTLS connection (LAN DTLS is flaky).
// RunHLB is RunHLRaw with a wall-clock budget instead of a fixed retry count:
// LAN DTLS drops some handshakes, so keep retrying until budgetSec seconds have
// passed.  First try usually succeeds in ~1s.  A failed attempt costs at most
// 4s now (it used to be budget/3), so a dead camera costs ~budgetSec, never
// budgetSec + a whole extra wait.
func RunHLB(url string, cmdID uint16, payload []byte, budgetSec int) ([]byte, error) {
	start := time.Now()
	lastErr := error(nil)
	est := 6000 // ms: what one failed attempt costs, learned from the last try
	for t := 0; ; t++ {
		used := int(time.Since(start).Milliseconds())
		if t > 0 && used + est > budgetSec*1000 {
			break // no room for another attempt inside the budget
		}
		left := budgetSec*1000 - used
		per := 4
		if per*1000 > left {
			per = int(left / 1000)
		}
		if per < 1 {
			per = 1
		}
		t0 := time.Now()
		c, err := DialCached(url)
		if c == nil {
			lastErr = err
			est = int(time.Since(t0).Milliseconds())
			if est < 1000 {
				est = 1000
			}
			time.Sleep(time.Duration(200*(t+1)) * time.Millisecond)
			continue
		}
		ok := func(r []byte) bool {
			return len(r) > 0
		}
		res, e := c.conn.WriteAndWaitIOCtrl(tutk.HL(cmdID, payload), ok, time.Duration(per)*time.Second)
		c.Close()
		if res != nil {
			return res, nil
		}
		lastErr = e
		est = int(time.Since(t0).Milliseconds())
		if est < 1000 {
			est = 1000
		}
		if est > 12000 {
			est = 12000
		}
		if used + est > budgetSec*1000 {
			break // another try would blow the budget
		}
		time.Sleep(time.Duration(200*(t+1)) * time.Millisecond)
	}
	return nil, lastErr
}

// Light: sw="" reads CMD 10788, otherwise writes CMD 10790 and never reads back.
// budgetSec is the whole-operation wall-clock limit.
func Light(url string, sw string, budgetSec int) (string, string, error) {
	if sw != "" {
		p := []byte(`{"floodlightInfo":{"protocolVersion":"1","switchActionType":"1","switch":"` + sw + `"}}`)
		res, err := RunHLB(url, 10790, p, budgetSec)
		if res == nil {
			return "", "WRITE FAILED: " + fmt.Sprint(err), err
		}
		return "", dump(res), nil
	}
	start := time.Now()
	lastErr := error(nil)
	for t := 0; ; t++ {
		// one read attempt (fresh DTLS connection) costs ~6s when it fails, so
		// only start one while that much of the budget is left
		left := budgetSec - int(time.Since(start).Milliseconds() / 1000)
		if t > 0 && left < 6 {
			break
		}
		if left <= 0 && t > 0 {
			break
		}
		res, err := RunHLB(url, 10788, []byte{}, left)
		if res != nil {
			_, body, good := tutk.ParseHL(res)
			if !good {
				body = res
			}
			s := field(body, "switch")
			if s != "?" {
				return s, "", nil
			}
			lastErr = fmt.Errorf("no switch field in read resp")
		} else {
			lastErr = err
		}
	}
	return "", "", lastErr
}

func field(body []byte, key string) string {
	pat := []byte(`"` + key + `":"`)
outer:
	for i := 0; i+len(pat) < len(body); i++ {
		for j := 0; j < len(pat); j++ {
			if body[i+j] != pat[j] {
				continue outer
			}
		}
		var out []byte
		for k := i + len(pat); k < len(body) && body[k] != '"'; k++ {
			out = append(out, body[k])
		}
		return string(out)
	}
	return "?"
}

func dump(b []byte) string {
	var s string
	for _, v := range b {
		if v >= 0x20 && v < 0x7f {
			s += string(rune(v))
		} else {
			s += "."
		}
	}
	i := strings.IndexByte(s, '{')
	j := strings.LastIndexByte(s, '}')
	if i >= 0 && j > i {
		return s[i:j+1]
	}
	return s
}
