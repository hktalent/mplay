// Package dlna 把 mplay 变成一个 UPNP/DLNA 媒体服务器（v3.4.2）。
//
// 目标很具体：电视、音箱、车机、BubbleUPnP、VLC、Sonos 这类设备在同一个
// 局域网里能「发现 mplay → 浏览曲库 → 直接拉流播放」，不用装 App、不用扫码。
//
// 实现范围（刻意收敛）：
//   - SSDP 发现：响应 M-SEARCH，周期性 NOTIFY alive/byebye；
//   - 设备描述 + 三个服务：ConnectionManager / ContentDirectory / AVTransport；
//   - ContentDirectory 只做 Browse：根目录下「全部歌曲 / 收藏 / 播放列表」；
//   - AVTransport 是个「代理控制点」：它不真的在本机播放，而是记住 URI 与
//     状态，让控制点（手机上那个 App）以为在控制一台渲染器。真正的解码在
//     拉流的那台设备上。
//
// 不做的：转码协商（DLNA 客户端自己声明能吃什么，我们统一给原始文件）、
// 图片/视频分类、订阅事件（GENA）——控制点大多能容忍没有事件订阅。
package dlna

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Item 是一首可投送的曲子。
type Item struct {
	ID       string
	Title    string
	Artist   string
	Album    string
	Duration float64 // 秒
	MIME     string
	Size     int64
}

// Options 是宿主（server 包）注入的回调。
type Options struct {
	FriendlyName string
	UUID         string
	// Items 返回根目录「全部歌曲」下的内容；Playlists 返回列表清单。
	Items     func() []Item
	Playlists func() []struct{ ID, Name string }
	// PlaylistItems 返回某张列表下的曲子。
	PlaylistItems func(id string) []Item
	Favorites     func() []Item
	// StreamURL 生成绝对地址（http://ip:port/media/{id}）。
	StreamURL func(id string) string
	CoverURL  func(id string) string
}

// Server 是 DLNA 协议层的全部状态。
type Server struct {
	o Options

	port int
	ip   string

	mu   sync.Mutex
	av   map[string]*avState // 按控制点的 clientID 分开记
	seen map[string]time.Time
}

type avState struct {
	URI      string
	Meta     string
	Playing  bool
	Position int64 // 毫秒
	Since    time.Time
	Duration float64
}

// New 建一个 DLNA 服务端。
func New(o Options) *Server {
	if strings.TrimSpace(o.FriendlyName) == "" {
		o.FriendlyName = "mplay"
	}
	if strings.TrimSpace(o.UUID) == "" {
		o.UUID = "uuid:mplay-0000-4000-8000-000000000001"
	}
	if !strings.HasPrefix(o.UUID, "uuid:") {
		o.UUID = "uuid:" + o.UUID
	}
	return &Server{o: o, av: map[string]*avState{}, seen: map[string]time.Time{}}
}

// SetAddr 告诉它自己在局域网里的地址（main 拿到真实端口后调用）。
func (s *Server) SetAddr(port int) {
	s.port = port
	s.ip = localIP()
}

// base 是本机的绝对前缀，例如 http://192.168.1.7:8737。
func (s *Server) base() string {
	ip := s.ip
	if ip == "" {
		ip = localIP()
	}
	return "http://" + ip + ":" + strconv.Itoa(s.port)
}

// BaseURL 是本机在局域网里的绝对前缀（给宿主拼流地址、给状态接口显示）。
func (s *Server) BaseURL() string { return s.base() }

// Port 是监听端口（未启动时为 0）。
func (s *Server) Port() int { return s.port }

// localIP 猜本机在局域网里的 IPv4：优先私有网段，跳过回环与 Docker/VPN 常见段。
func localIP() string {
	ifs, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	var fallback string
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipnet.IP.To4()
			if v4 == nil {
				continue
			}
			s := v4.String()
			switch {
			case strings.HasPrefix(s, "192.168."), strings.HasPrefix(s, "10."):
				return s
			case strings.HasPrefix(s, "172."):
				if n, _ := strconv.Atoi(strings.Split(s, ".")[1]); n >= 16 && n <= 31 {
					return s
				}
			case strings.HasPrefix(s, "169.254."), strings.HasPrefix(s, "172.17."):
				// 链路本地 / Docker 默认桥，基本不会是用户想投的那块网卡。
			default:
				if fallback == "" {
					fallback = s
				}
			}
		}
	}
	if fallback != "" {
		return fallback
	}
	return "127.0.0.1"
}

// ---------- HTTP 路由 ----------

// Handler 返回 /dlna/ 下的全部端点。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /dlna/desc.xml", s.desc)
	mux.HandleFunc("GET /dlna/cds.xml", func(w http.ResponseWriter, r *http.Request) { s.scpd(w, scpdContentDirectory) })
	mux.HandleFunc("GET /dlna/cm.xml", func(w http.ResponseWriter, r *http.Request) { s.scpd(w, scpdConnectionManager) })
	mux.HandleFunc("GET /dlna/avt.xml", func(w http.ResponseWriter, r *http.Request) { s.scpd(w, scpdAVTransport) })
	mux.HandleFunc("POST /dlna/ctl/cds", func(w http.ResponseWriter, r *http.Request) { s.control(w, r, "cds") })
	mux.HandleFunc("POST /dlna/ctl/cm", func(w http.ResponseWriter, r *http.Request) { s.control(w, r, "cm") })
	mux.HandleFunc("POST /dlna/ctl/avt", func(w http.ResponseWriter, r *http.Request) { s.control(w, r, "avt") })
	mux.HandleFunc("GET /dlna/state", s.stateJSON)
	return mux
}

func (s *Server) desc(w http.ResponseWriter, r *http.Request) {
	base := s.base()
	body := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
 <specVersion><major>1</major><minor>0</minor></specVersion>
 <device>
  <deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType>
  <friendlyName>%s</friendlyName>
  <manufacturer>mplay</manufacturer>
  <manufacturerURL>https://github.com/hktalent/mplay</manufacturerURL>
  <modelName>mplay</modelName>
  <modelDescription>mplay 曲库（UPnP/DLNA MediaServer）</modelDescription>
  <UDN>%s</UDN>
  <dlna:X_DLNADOC xmlns:dlna="urn:schemas-dlna-org:device-1-0">DMS-1.50</dlna:X_DLNADOC>
  <serviceList>
   <service>
    <serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType>
    <serviceId>urn:upnp-org:serviceId:ContentDirectory</serviceId>
    <SCPDURL>/dlna/cds.xml</SCPDURL>
    <controlURL>/dlna/ctl/cds</controlURL>
    <eventSubURL>/dlna/ctl/cds</eventSubURL>
   </service>
   <service>
    <serviceType>urn:schemas-upnp-org:service:ConnectionManager:1</serviceType>
    <serviceId>urn:upnp-org:serviceId:ConnectionManager</serviceId>
    <SCPDURL>/dlna/cm.xml</SCPDURL>
    <controlURL>/dlna/ctl/cm</controlURL>
    <eventSubURL>/dlna/ctl/cm</eventSubURL>
   </service>
   <service>
    <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
    <serviceId>urn:upnp-org:serviceId:AVTransport</serviceId>
    <SCPDURL>/dlna/avt.xml</SCPDURL>
    <controlURL>/dlna/ctl/avt</controlURL>
    <eventSubURL>/dlna/ctl/avt</eventSubURL>
   </service>
  </serviceList>
 </device>
</root>`, html.EscapeString(s.o.FriendlyName), s.o.UUID)
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	_, _ = io.WriteString(w, body)
	_ = base
}

func (s *Server) scpd(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	_, _ = io.WriteString(w, body)
}

// stateJSON 是给网页端/状态接口看的：现在有多少控制点、在放什么。
func (s *Server) stateJSON(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	type view struct {
		URI     string `json:"uri"`
		Playing bool   `json:"playing"`
		Pos     int64  `json:"position"`
		Title   string `json:"title,omitempty"`
	}
	out := make([]view, 0, len(s.av))
	for cid, st := range s.av {
		out = append(out, view{URI: st.URI, Playing: st.Playing, Pos: s.positionLocked(st), Title: cid})
	}
	n := len(s.av)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	fmt.Fprintf(w, `{"friendlyName":%q,"base":%q,"device":"%s","controllers":%d,"sessions":%s}`,
		s.o.FriendlyName, s.base(), s.o.UUID, n, mustJSON(out))
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// ---------- SOAP ----------

// soapArgs 把 SOAP body 解析成「参数名 → 文本」。
// 不用正则：urn 里的冒号和命名空间前缀会让人写出漏字段的表达式
// （早版的 ObjectID 就是这么丢的）。这里用标准库建树，剥掉
// Envelope/Body 两层，动作元素的直接子元素就是参数。
func soapArgs(body []byte) map[string]string {
	out := map[string]string{}
	root := parseTree(body)
	if root == nil {
		return out
	}
	n := root
	for n.name == "Envelope" || n.name == "Body" {
		if len(n.kids) == 0 {
			return out
		}
		n = n.kids[0]
	}
	for _, k := range n.kids {
		if len(k.kids) > 0 {
			// CurrentURIMetaData 里嵌着 DIDL-XML，按原文整段取出。
			out[k.name] = looseTag(string(body), k.name)
			continue
		}
		out[k.name] = strings.TrimSpace(k.text.String())
	}
	return out
}

type soapNode struct {
	name string
	text strings.Builder
	kids []*soapNode
}

func parseTree(body []byte) *soapNode {
	dec := xml.NewDecoder(bytes.NewReader(body))
	var root *soapNode
	var stack []*soapNode
	for {
		tok, err := dec.Token()
		if err != nil {
			return root
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &soapNode{name: t.Name.Local}
			if len(stack) > 0 {
				stack[len(stack)-1].kids = append(stack[len(stack)-1].kids, n)
			} else if root == nil {
				root = n
			}
			stack = append(stack, n)
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text.Write([]byte(t))
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
}

// looseTag 抓「内含子元素」的字段原文（目前只有 CurrentURIMetaData）。
// 它是一段被转义过的 DIDL-XML，需要原样保留给控制点再解析。
func looseTag(body, name string) string {
	i := strings.Index(body, ":"+name+">")
	if i < 0 {
		i = strings.Index(body, "<"+name+">")
		if i < 0 {
			return ""
		}
		rest := body[i+len(name)+2:]
		if end := strings.Index(rest, "</"+name+">"); end >= 0 {
			return xmlUnescape(rest[:end])
		}
		return ""
	}
	rest := body[i+len(name)+2:]
	if end := strings.Index(rest, "</"); end >= 0 {
		return xmlUnescape(rest[:end])
	}
	return ""
}

func xmlUnescape(s string) string {
	var b strings.Builder
	_ = xml.Unmarshal([]byte("<x>"+s+"</x>"), new(struct{}))
	b.WriteString(s)
	r := strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'", "&amp;", "&")
	return r.Replace(b.String())
}

// control 是三个服务的统一入口：按 SOAPAction 分派，回 SOAP 响应。
func (s *Server) control(w http.ResponseWriter, r *http.Request, svc string) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	action := "?"
	if a := r.Header.Get("SOAPAction"); a != "" {
		a = strings.Trim(a, `"`)
		if i := strings.LastIndex(a, "#"); i >= 0 {
			action = a[i+1:]
		}
	}
	args := soapArgs(body)
	var payload string
	switch svc {
	case "cds":
		payload = s.cdsAction(action, args)
	case "cm":
		payload = s.cmAction(action)
	case "avt":
		payload = s.avtAction(w, r, action, args)
	}
	env := `<?xml version="1.0" encoding="utf-8"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">
 <s:Body><u:%sResponse xmlns:u="urn:schemas-upnp-org:service:%s:1">%s</u:%sResponse></s:Body>
</s:Envelope>`
	svcType := map[string]string{"cds": "ContentDirectory", "cm": "ConnectionManager", "avt": "AVTransport"}[svc]
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	w.Header().Set("EXT", "")
	_, _ = io.WriteString(w, fmt.Sprintf(env, action, svcType, payload, action))
}

func (s *Server) cmAction(action string) string {
	switch action {
	case "GetProtocolInfo":
		return `<Source>http-get:*:audio/mpeg:*,http-get:*:audio/mp4:*,http-get:*:audio/flac:*,http-get:*:audio/x-flac:*,http-get:*:audio/ogg:*,http-get:*:audio/x-wav:*,http-get:*:video/mp4:*</Source><Sink></Sink>`
	case "GetCurrentConnectionIDs":
		return `<ConnectionIDs>0</ConnectionIDs>`
	case "GetCurrentConnectionInfo":
		return `<RcsID>0</RcsID><AVTransportID>0</AVTransportID><ProtocolInfo></ProtocolInfo><PeerConnectionManager></PeerConnectionManager><PeerConnectionID>-1</PeerConnectionID><Direction>Output</Direction><Status>OK</Status>`
	}
	return ""
}

// ---------- ContentDirectory ----------

func (s *Server) cdsAction(action string, a map[string]string) string {
	switch action {
	case "GetSearchCapabilities":
		return `<SearchCaps>dc:title</SearchCaps>`
	case "GetSortCapabilities":
		return `<SortCaps>dc:title,upnp:artist,upnp:album</SortCaps>`
	case "GetSystemUpdateID":
		return `<Id>1</Id>`
	case "Browse":
		return s.browse(a["ObjectID"], a["BrowseFlag"], a["StartingIndex"], a["RequestedCount"])
	}
	return ""
}

type didlItem struct {
	ID       string
	Parent   string
	Title    string
	Artist   string
	Album    string
	Class    string
	Duration float64
	MIME     string
	Size     int64
	URL      string
	Cover    string
}

func (s *Server) browse(objectID, flag, startRaw, countRaw string) string {
	start, _ := strconv.Atoi(startRaw)
	count, _ := strconv.Atoi(countRaw)
	if objectID == "" {
		objectID = "0"
	}
	var items []didlItem
	total := 0

	addItem := func(it Item, parent string) {
		items = append(items, didlItem{
			ID: it.ID, Parent: parent, Title: it.Title, Artist: it.Artist, Album: it.Album,
			Class: "object.item.audioItem.musicTrack", Duration: it.Duration,
			MIME: firstNonEmpty(it.MIME, "audio/mpeg"), Size: it.Size,
			URL: s.o.StreamURL(it.ID), Cover: s.o.CoverURL(it.ID),
		})
	}
	addContainer := func(id, parent, title, class string) {
		items = append(items, didlItem{ID: id, Parent: parent, Title: title, Class: class})
	}

	switch objectID {
	case "0":
		addContainer("audio", "0", "全部歌曲", "object.container.storageFolder")
		addContainer("fav", "0", "收藏", "object.container.storageFolder")
		addContainer("pl", "0", "播放列表", "object.container.storageFolder")
	case "audio":
		if s.o.Items != nil {
			for _, it := range s.o.Items() {
				addItem(it, "audio")
			}
		}
	case "fav":
		if s.o.Favorites != nil {
			for _, it := range s.o.Favorites() {
				addItem(it, "fav")
			}
		}
	case "pl":
		if s.o.Playlists != nil {
			for _, p := range s.o.Playlists() {
				addContainer("pl:"+p.ID, "pl", p.Name, "object.container.playlistContainer")
			}
		}
	default:
		if strings.HasPrefix(objectID, "pl:") && s.o.PlaylistItems != nil {
			for _, it := range s.o.PlaylistItems(strings.TrimPrefix(objectID, "pl:")) {
				addItem(it, objectID)
			}
		}
	}

	total = len(items)
	if start > 0 {
		if start >= len(items) {
			items = nil
		} else {
			items = items[start:]
		}
	}
	if count > 0 && len(items) > count {
		items = items[:count]
	}
	if strings.EqualFold(flag, "BrowseMetadata") {
		// 元数据请求：回传对象自身即可（0 = 根）。
		meta := didlItem{ID: objectID, Parent: "-1", Title: "mplay", Class: "object.container.storageFolder"}
		switch {
		case objectID == "audio":
			meta.Parent, meta.Title, meta.Class = "0", "全部歌曲", "object.container.storageFolder"
		case objectID == "fav":
			meta.Parent, meta.Title, meta.Class = "0", "收藏", "object.container.storageFolder"
		case objectID == "pl":
			meta.Parent, meta.Title, meta.Class = "0", "播放列表", "object.container.playlistContainer"
		}
		if s.o.Items != nil && !strings.HasPrefix(objectID, "pl:") && objectID != "audio" {
			for _, it := range s.o.Items() {
				if it.ID == objectID {
					meta = didlItem{ID: it.ID, Parent: "audio", Title: it.Title, Artist: it.Artist,
						Album: it.Album, Class: "object.item.audioItem.musicTrack", Duration: it.Duration,
						MIME: firstNonEmpty(it.MIME, "audio/mpeg"), Size: it.Size,
						URL: s.o.StreamURL(it.ID), Cover: s.o.CoverURL(it.ID)}
				}
			}
		}
		return cdsResult(didl(meta, nil, 0, 1), 1, 1)
	}
	return cdsResult(didl(didlItem{ID: objectID, Parent: "-1", Title: "mplay", Class: "object.container.storageFolder"}, items, total, len(items)), total, len(items))
}

func cdsResult(didlXML string, total, returned int) string {
	return fmt.Sprintf(`<Result>%s</Result><NumberReturned>%d</NumberReturned><TotalMatches>%d</TotalMatches><UpdateID>1</UpdateID>`,
		html.EscapeString(didlXML), returned, total)
}

// didl 生成 DIDL-Lite 文档。DLNA 控制点对这段 XML 相当挑剔：
// 命名空间、upnp:class、protocolInfo 三样缺一个就会「看得见条目但点不开」。
func didl(self didlItem, items []didlItem, total, returned int) string {
	var b strings.Builder
	b.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:dlna="urn:schemas-dlna-org:metadata-1-0/">`)
	writeOne := func(it didlItem) {
		parent := it.Parent
		if parent == "" {
			parent = "0"
		}
		if strings.HasPrefix(it.Class, "object.container") {
			fmt.Fprintf(&b, `<container id="%s" parentID="%s" restricted="1"><dc:title>%s</dc:title><upnp:class>%s</upnp:class></container>`,
				html.EscapeString(it.ID), html.EscapeString(parent), html.EscapeString(it.Title), it.Class)
			return
		}
		fmt.Fprintf(&b, `<item id="%s" parentID="%s" restricted="1"><dc:title>%s</dc:title>`,
			html.EscapeString(it.ID), html.EscapeString(parent), html.EscapeString(it.Title))
		if it.Artist != "" {
			fmt.Fprintf(&b, `<upnp:artist>%s</upnp:artist><dc:creator>%s</dc:creator>`, html.EscapeString(it.Artist), html.EscapeString(it.Artist))
		}
		if it.Album != "" {
			fmt.Fprintf(&b, `<upnp:album>%s</upnp:album>`, html.EscapeString(it.Album))
		}
		if it.Cover != "" {
			fmt.Fprintf(&b, `<upnp:albumArtURI dlna:profileID="JPEG_TN">%s</upnp:albumArtURI>`, html.EscapeString(it.Cover))
		}
		fmt.Fprintf(&b, `<upnp:class>%s</upnp:class>`, it.Class)
		res := fmt.Sprintf(`<res protocolInfo="http-get:*:%s:*"`, it.MIME)
		if it.Size > 0 {
			res += fmt.Sprintf(` size="%d"`, it.Size)
		}
		if it.Duration > 0 {
			res += fmt.Sprintf(` duration="%s"`, durationStr(it.Duration))
		}
		res += fmt.Sprintf(`>%s</res></item>`, html.EscapeString(it.URL))
		b.WriteString(res)
	}
	if self.ID != "" && len(items) == 0 {
		writeOne(self)
	} else if self.ID != "" && self.Class == "object.container.storageFolder" && total == 1 && returned == 1 {
		writeOne(self)
	}
	for _, it := range items {
		writeOne(it)
	}
	b.WriteString(`</DIDL-Lite>`)
	return b.String()
}

func durationStr(sec float64) string {
	if sec <= 0 {
		return ""
	}
	total := int(sec + 0.5)
	return fmt.Sprintf("%d:%02d:%02d", total/3600, (total%3600)/60, total%60)
}

func firstNonEmpty(a ...string) string {
	for _, v := range a {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ---------- AVTransport ----------

func (s *Server) positionLocked(st *avState) int64 {
	if st.Playing {
		return st.Position + time.Since(st.Since).Milliseconds()
	}
	return st.Position
}

func (s *Server) avStateFor(cid string) *avState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.av[cid]
	if !ok {
		st = &avState{}
		s.av[cid] = st
	}
	return st
}

func (s *Server) avtAction(w http.ResponseWriter, r *http.Request, action string, a map[string]string) string {
	cid := a["InstanceID"]
	if cid == "" {
		cid = "0"
	}
	st := s.avStateFor(cid)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch action {
	case "SetAVTransportURI", "SetNextAVTransportURI":
		st.URI = a["CurrentURI"]
		st.Meta = a["CurrentURIMetaData"]
		st.Playing = false
		st.Position = 0
		st.Since = time.Now()
		st.Duration = s.durationOf(st.URI, st.Meta)
		return ""
	case "Play":
		st.Playing = true
		st.Since = time.Now()
		return ""
	case "Pause":
		st.Position = s.positionLocked(st)
		st.Playing = false
		return ""
	case "Stop":
		st.Position = 0
		st.Playing = false
		return ""
	case "Seek":
		if v := a["Target"]; v != "" {
			st.Position = parseClock(v)
			st.Since = time.Now()
		}
		return ""
	case "GetTransportInfo":
		state := "STOPPED"
		if st.Playing {
			state = "PLAYING"
		} else if st.URI != "" {
			state = "PAUSED_PLAYBACK"
		}
		return fmt.Sprintf(`<CurrentTransportState>%s</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus><CurrentSpeed>1</CurrentSpeed>`, state)
	case "GetPositionInfo":
		pos := s.positionLocked(st)
		return fmt.Sprintf(`<Track>1</Track><TrackDuration>%s</TrackDuration><TrackMetaData>%s</TrackMetaData><TrackURI>%s</TrackURI><RelTime>%s</RelTime><AbsTime>%s</AbsTime><RelCount>0</RelCount><AbsCount>0</AbsCount>`,
			durationStr(st.Duration), html.EscapeString(st.Meta), html.EscapeString(st.URI),
			clock(pos), clock(pos))
	case "GetMediaInfo":
		return fmt.Sprintf(`<NrTracks>1</NrTracks><MediaDuration>%s</MediaDuration><CurrentURI>%s</CurrentURI><CurrentURIMetaData>%s</CurrentURIMetaData><NextURI></NextURI><NextURIMetaData></NextURIMetaData><PlayMedium>NETWORK</PlayMedium><RecordMedium>NOT_IMPLEMENTED</RecordMedium><WriteStatus>NOT_IMPLEMENTED</WriteStatus>`,
			durationStr(st.Duration), html.EscapeString(st.URI), html.EscapeString(st.Meta))
	case "GetDeviceCapabilities":
		return `<PlayMedia>NETWORK</PlayMedia><RecMedia>NOT_IMPLEMENTED</RecMedia><RecQualityModes>NOT_IMPLEMENTED</RecQualityModes>`
	case "GetTransportSettings":
		return `<PlayMode>NORMAL</PlayMode><RecQualityMode>NOT_IMPLEMENTED</RecQualityMode>`
	case "GetCurrentTransportActions":
		return `<Actions>Play,Pause,Stop,Seek</Actions>`
	}
	return ""
}

// durationOf 猜当前曲目的时长：优先用控制点给的 DIDL 元数据里的 duration 属性，
// 拿不到就按 URI 末段的 id 回曲库里查（这样电视上的进度条才不会一直是 0:00:00）。
func (s *Server) durationOf(uri, meta string) float64 {
	if meta != "" {
		if i := strings.Index(meta, "duration=\""); i >= 0 {
			rest := meta[i+len("duration=\""):]
			if end := strings.Index(rest, "\""); end > 0 {
				if v := parseDuration(rest[:end]); v > 0 {
					return v
				}
			}
		}
	}
	if uri == "" || s.o.Items == nil {
		return 0
	}
	trimmed := strings.TrimRight(uri, "/")
	id := trimmed[strings.LastIndex(trimmed, "/")+1:]
	if i := strings.IndexAny(id, "?#"); i >= 0 {
		id = id[:i]
	}
	if id == "" {
		return 0
	}
	for _, it := range s.o.Items() {
		if it.ID == id {
			return it.Duration
		}
	}
	return 0
}

func parseDuration(v string) float64 {
	parts := strings.Split(strings.TrimSpace(v), ":")
	if len(parts) != 3 {
		return 0
	}
	h, _ := strconv.ParseFloat(parts[0], 64)
	m, _ := strconv.ParseFloat(parts[1], 64)
	sec, _ := strconv.ParseFloat(parts[2], 64)
	return h*3600 + m*60 + sec
}

func clock(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	total := ms / 1000
	return fmt.Sprintf("%d:%02d:%02d", total/3600, (total%3600)/60, total%60)
}

func parseClock(v string) int64 {
	parts := strings.Split(strings.TrimSpace(v), ":")
	if len(parts) != 3 {
		return 0
	}
	h, _ := strconv.ParseInt(parts[0], 10, 64)
	m, _ := strconv.ParseInt(parts[1], 10, 64)
	sec := strings.Split(parts[2], ".")
	s, _ := strconv.ParseInt(sec[0], 10, 64)
	return ((h*3600 + m*60 + s) * 1000)
}
