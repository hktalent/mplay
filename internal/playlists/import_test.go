package playlists

import "testing"

const sampleXML = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Major Version</key><integer>1</integer>
  <key>Tracks</key>
  <dict>
    <key>101</key>
    <dict>
      <key>Track ID</key><integer>101</integer>
      <key>Name</key><string>晴天</string>
      <key>Artist</key><string>周杰伦</string>
      <key>Album</key><string>叶惠美</string>
      <key>Total Time</key><integer>269000</integer>
      <key>Location</key><string>file:///Users/me/Music/Music/Media.localized/Music/%E5%91%A8%E6%9D%B0%E4%BC%A6/%E6%99%B4%E5%A4%A9.mp3</string>
    </dict>
    <key>102</key>
    <dict>
      <key>Name</key><string>稻香</string>
      <key>Total Time</key><integer>223000</integer>
      <key>Location</key><string>file:///Users/me/Music/x.flac</string>
    </dict>
    <key>103</key>
    <dict>
      <key>Artist</key><string>没名字的</string>
    </dict>
  </dict>
  <key>Playlists</key>
  <array>
    <dict>
      <key>Name</key><string>通勤</string>
      <key>Playlist Items</key>
      <array>
        <dict><key>Track ID</key><integer>101</integer></dict>
        <dict><key>Track ID</key><integer>102</integer></dict>
        <dict><key>Track ID</key><integer>999</integer></dict>
        <dict><key>Track ID</key><integer>103</integer></dict>
      </array>
    </dict>
    <dict>
      <key>Name</key><string>空列表</string>
      <key>Playlist Items</key><array></array>
    </dict>
  </array>
</dict>
</plist>`

func TestParseLibraryXML(t *testing.T) {
	imp, err := ParseLibraryXML([]byte(sampleXML))
	if err != nil {
		t.Fatal(err)
	}
	if len(imp.Playlists) != 1 {
		t.Fatalf("应当只有 1 张有内容的列表，得到 %d", len(imp.Playlists))
	}
	p := imp.Playlists[0]
	if p.Name != "通勤" || p.Source != "xml" {
		t.Fatalf("列表头不对: %+v", p)
	}
	// 999 不存在、103 没名字 → 都被跳过
	if len(p.Tracks) != 2 {
		t.Fatalf("曲目数应为 2，得到 %d: %+v", len(p.Tracks), p.Tracks)
	}
	if p.Tracks[0].Title != "晴天" || p.Tracks[0].Artist != "周杰伦" {
		t.Fatalf("第一首不对: %+v", p.Tracks[0])
	}
	if p.Tracks[0].Duration < 268 || p.Tracks[0].Duration > 270 {
		t.Fatalf("时长没从毫秒换算: %v", p.Tracks[0].Duration)
	}
	if p.Tracks[0].Path != "/Users/me/Music/Music/Media.localized/Music/周杰伦/晴天.mp3" {
		t.Fatalf("file:// 路径没解码: %q", p.Tracks[0].Path)
	}
	if imp.Skipped != 2 {
		t.Fatalf("跳过数应为 2，得到 %d", imp.Skipped)
	}
}

func TestParseMusicDump(t *testing.T) {
	dump := "P\t通勤\n" +
		"T\t晴天\t周杰伦\t叶惠美\t269\t/Users/me/a.mp3\n" +
		"T\t\t无标题\n" + // 空歌名，跳过
		"P\t健身\n" +
		"T\tStronger\tKanye West\t\t213\t\n"
	imp := ParseMusicDump(dump)
	if len(imp.Playlists) != 2 {
		t.Fatalf("应有 2 张列表，得到 %d", len(imp.Playlists))
	}
	if imp.Playlists[0].Name != "通勤" || len(imp.Playlists[0].Tracks) != 1 {
		t.Fatalf("第一张不对: %+v", imp.Playlists[0])
	}
	if imp.Playlists[1].Tracks[0].Title != "Stronger" || imp.Playlists[1].Tracks[0].Duration != 213 {
		t.Fatalf("第二张不对: %+v", imp.Playlists[1].Tracks[0])
	}
	if imp.Skipped != 1 {
		t.Fatalf("跳过数应为 1，得到 %d", imp.Skipped)
	}
}

func TestParseM3U(t *testing.T) {
	text := "#EXTM3U\n#EXTINF:269,周杰伦 - 晴天\n/Users/me/晴天.mp3\n#EXTINF:213,\n/Users/me/Stronger.flac\n# 注释\n"
	imp := ParseM3U(text)
	if len(imp.Playlists) != 1 || len(imp.Playlists[0].Tracks) != 2 {
		t.Fatalf("M3U 解析不对: %+v", imp)
	}
	tr := imp.Playlists[0].Tracks
	if tr[0].Artist != "周杰伦" || tr[0].Title != "晴天" || tr[0].Duration != 269 {
		t.Fatalf("第一首不对: %+v", tr[0])
	}
	// 没有 label 时用文件名兜底
	if tr[1].Title != "Stronger" {
		t.Fatalf("应从文件名兜底: %+v", tr[1])
	}
}

func TestParseLibraryXMLRejectsGarbage(t *testing.T) {
	if _, err := ParseLibraryXML([]byte("<html>nope</html>")); err == nil {
		t.Fatal("非 plist 应当报错")
	}
}
