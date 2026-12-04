package dlna

// ssdp.go 是 SSDP 发现（v3.4.2）：控制点靠它「看」到 mplay。
//
// 两个方向：
//   - 被动：监听 239.255.255.250:1900，回 M-SEARCH（设备想找就答）；
//   - 主动：每 15 分钟 multicast 一次 NOTIFY ssdp:alive，退出时 ssdp:byebye，
//     这样电视里的媒体源列表不会挂着一个已经关掉的条目。
//
// 这里不做接口枚举/多网卡分别发送：家用场景一台机器一块网卡就够，
// 真要多网卡对每个网卡各起一个 goroutine 即可（见 Start 的注释）。

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	ssdpAddr  = "239.255.255.250:1900"
	maxAgeSec = 1800
)

// Start 起 SSDP 应答与通告。addr 形如 "127.0.0.1:8737" 或 ":8737"，
// 只用来取端口；对外公布的是局域网 IP。
func (s *Server) Start(ctx context.Context, listenAddr string) {
	_, portStr, err := net.SplitHostPort(listenAddr)
	if err == nil {
		if p, e := strconv.Atoi(portStr); e == nil && p > 0 {
			s.port = p
		}
	}
	if s.ip == "" {
		s.ip = localIP()
	}
	go s.serveSSDP(ctx)
}

func (s *Server) ssdpTargets() []string {
	return []string{
		"upnp:rootdevice",
		s.o.UUID,
		"urn:schemas-upnp-org:device:MediaServer:1",
		"urn:schemas-upnp-org:service:ContentDirectory:1",
		"urn:schemas-upnp-org:service:ConnectionManager:1",
		"urn:schemas-upnp-org:service:AVTransport:1",
	}
}

func (s *Server) serveSSDP(ctx context.Context) {
	group, err := net.ResolveUDPAddr("udp4", ssdpAddr)
	if err != nil {
		return
	}
	// ListenMulticastUDP 在各平台都会设置 SO_REUSEADDR，多个实例并存不会互抢。
	conn, err := net.ListenMulticastUDP("udp4", nil, group)
	if err != nil {
		// 拿不到组播（容器/权限受限）就安静退出：DLNA 只是增益，不该影响主服务。
		return
	}
	defer conn.Close()
	_ = conn.SetReadBuffer(64 << 10)

	// 上线先吆喝三轮（丢包很常见），之后每 maxAge/3 一次。
	go func() {
		for i := 0; i < 3; i++ {
			s.notify("ssdp:alive")
			select {
			case <-ctx.Done():
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
		t := time.NewTicker(maxAgeSec / 3 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				s.notify("ssdp:byebye")
				return
			case <-t.C:
				s.notify("ssdp:alive")
			}
		}
	}()

	buf := make([]byte, 2048)
	for {
		if ctx.Err() != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			continue
		}
		msg := string(buf[:n])
		if !strings.HasPrefix(strings.ToUpper(msg), "M-SEARCH") {
			continue
		}
		st := headerValue(msg, "ST")
		if st == "" {
			continue
		}
		if !s.matchST(st) {
			continue
		}
		// 回应单播回请求方：这是规范要求，回组播会让整网设备互相刷屏。
		resp := s.searchResponse(st)
		if out, err := net.DialUDP("udp4", nil, src); err == nil {
			_, _ = out.Write([]byte(resp))
			_ = out.Close()
		}
	}
}

func (s *Server) matchST(st string) bool {
	if st == "ssdp:all" {
		return true
	}
	for _, t := range s.ssdpTargets() {
		if t == st {
			return true
		}
	}
	return false
}

func (s *Server) searchResponse(st string) string {
	return "HTTP/1.1 200 OK\r\n" +
		"CACHE-CONTROL: max-age=" + strconv.Itoa(maxAgeSec) + "\r\n" +
		"DATE: " + time.Now().UTC().Format(http.TimeFormat) + "\r\n" +
		"EXT:\r\n" +
		"LOCATION: " + s.base() + "/dlna/desc.xml\r\n" +
		"SERVER: " + serverHeader() + "\r\n" +
		"ST: " + st + "\r\n" +
		"USN: " + s.usn(st) + "\r\n" +
		"BOOTID.UPNP.ORG: 1\r\n" +
		"CONFIGID.UPNP.ORG: 1\r\n" +
		"\r\n"
}

func (s *Server) usn(st string) string {
	if st == s.o.UUID {
		return s.o.UUID
	}
	return s.o.UUID + "::" + st
}

func (s *Server) notify(nt string) {
	addr, err := net.ResolveUDPAddr("udp4", ssdpAddr)
	if err != nil {
		return
	}
	conn, err := net.DialUDP("udp4", nil, addr)
	if err != nil {
		return
	}
	defer conn.Close()
	for _, st := range s.ssdpTargets() {
		msg := "NOTIFY * HTTP/1.1\r\n" +
			"HOST: " + ssdpAddr + "\r\n" +
			"CACHE-CONTROL: max-age=" + strconv.Itoa(maxAgeSec) + "\r\n" +
			"LOCATION: " + s.base() + "/dlna/desc.xml\r\n" +
			"SERVER: " + serverHeader() + "\r\n" +
			"NT: " + st + "\r\n" +
			"NTS: " + nt + "\r\n" +
			"USN: " + s.usn(st) + "\r\n" +
			"BOOTID.UPNP.ORG: 1\r\n" +
			"CONFIGID.UPNP.ORG: 1\r\n" +
			"\r\n"
		_, _ = conn.Write([]byte(msg))
	}
}

func serverHeader() string {
	return fmt.Sprintf("Darwin/1.0 UPnP/1.0 mplay/1.0")
}

func headerValue(msg, name string) string {
	for _, line := range strings.Split(msg, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		if i := strings.Index(line, ":"); i > 0 {
			if strings.EqualFold(strings.TrimSpace(line[:i]), name) {
				return strings.TrimSpace(line[i+1:])
			}
		}
	}
	return ""
}
