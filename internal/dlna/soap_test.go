package dlna

import "testing"

const browseBody = `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:Browse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><ObjectID>audio</ObjectID><BrowseFlag>BrowseDirectChildren</BrowseFlag><StartingIndex>0</StartingIndex><RequestedCount>5</RequestedCount></u:Browse></s:Body></s:Envelope>`

const avtBody = `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:SetAVTransportURI xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"><InstanceID>0</InstanceID><CurrentURI>http://x/media/a</CurrentURI><CurrentURIMetaData>&lt;DIDL-Lite&gt;&lt;item&gt;&lt;dc:title&gt;歌&lt;/dc:title&gt;&lt;/item&gt;&lt;/DIDL-Lite&gt;</CurrentURIMetaData></u:SetAVTransportURI></s:Body></s:Envelope>`

func TestSoapArgsBrowse(t *testing.T) {
	got := soapArgs([]byte(browseBody))
	if got["ObjectID"] != "audio" || got["BrowseFlag"] != "BrowseDirectChildren" || got["RequestedCount"] != "5" {
		t.Fatalf("bad args: %#v", got)
	}
}

func TestSoapArgsAVT(t *testing.T) {
	got := soapArgs([]byte(avtBody))
	if got["CurrentURI"] == "" || got["CurrentURIMetaData"] == "" || got["InstanceID"] != "0" {
		t.Fatalf("bad args: %#v", got)
	}
	t.Logf("meta=%q", got["CurrentURIMetaData"])
}

func TestBrowseTree(t *testing.T) {
	s := New(Options{
		FriendlyName: "t",
		Items:        func() []Item { return []Item{{ID: "x1", Title: "歌一", Artist: "甲", Duration: 61}} },
		StreamURL:    func(id string) string { return "http://h/media/" + id },
		CoverURL:     func(id string) string { return "http://h/cover/" + id },
	})
	res := s.browse("audio", "BrowseDirectChildren", "0", "10")
	if !contains(res, "x1") || !contains(res, "1:01") || !contains(res, "NumberReturned&gt;1") && !contains(res, "NumberReturned>1") {
		t.Fatalf("unexpected browse result: %s", res)
	}
	root := s.browse("0", "BrowseDirectChildren", "0", "0")
	if !contains(root, "全部歌曲") {
		t.Fatalf("root missing container: %s", root)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
