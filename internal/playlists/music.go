package playlists

// MusicScript 让 macOS 的「音乐」App 把所有普通播放列表连同曲目吐成
// ParseMusicDump 认识的制表符文本。
//
// 只读：不创建、不改动、不播放任何东西。字段里的制表符与换行压成空格，
// 免得一首歌名把整行切坏。
const MusicScript = `
on clean(s)
	set s to s as text
	set s to my replaceText(s, tab, " ")
	set s to my replaceText(s, linefeed, " ")
	set s to my replaceText(s, return, " ")
	return s
end clean

on replaceText(theText, searchString, replacementString)
	set AppleScript's text item delimiters to searchString
	set theTextItems to every text item of theText
	set AppleScript's text item delimiters to replacementString
	set theText to theTextItems as text
	set AppleScript's text item delimiters to ""
	return theText
end replaceText

tell application "Music"
	set out to ""
	repeat with p in every user playlist
		try
			set pname to my clean(name of p)
			if pname is "" then
				set pname to "未命名列表"
			end if
			set trks to every track of p
			if (count of trks) > 0 then
				set out to out & "P" & tab & pname & linefeed
				repeat with t in trks
					try
						set tn to my clean(name of t)
						set ta to ""
						set tb to ""
						set td to 0
						set tl to ""
						try
							set ta to my clean(artist of t)
						end try
						try
							set tb to my clean(album of t)
						end try
						try
							set td to (duration of t) as integer
						end try
						try
							set tl to (POSIX path of (location of t))
						end try
						if tn is not "" then
							set out to out & "T" & tab & tn & tab & ta & tab & tb & tab & (td as text) & tab & tl & linefeed
						end if
					end try
				end repeat
			end if
		end try
	end repeat
	return out
end tell
`
