package main

import (
	"unicode/utf8"

	"github.com/dougmaitelli/Campfire/plugins/sdk"
)

func main() {}

//export handle
func handle() int32 { return sdk.Run(send) }

func required(key string, out []byte) string {
	n := sdk.Read(key, out)
	if n <= 0 || n > len(out) {
		return ""
	}
	return string(out[:n])
}

func validToken(token string) bool {
	// The credential must stay in a single URL path segment.
	for _, c := range token {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == ':', c == '-', c == '_':
		default:
			return false
		}
	}
	return token != ""
}

func send() int32 {
	var buf [8192]byte
	token := required("setting.bot_token", buf[:256])
	chat := required("setting.chat_id", buf[:256])
	server := required("event.server_id", buf[:256])
	title := required("event.title", buf[:1024])
	if !validToken(token) || chat == "" || server == "" || title == "" {
		return sdk.Failed
	}

	text := "[" + server + "] " + title
	n := sdk.Read("event.body", buf[:])
	if n < sdk.Missing || n > len(buf) {
		return sdk.Failed
	}
	if n > 0 {
		// Limit bytes, not characters, without splitting a UTF-8 sequence.
		if limit := 4096 - len(text) - 1; n > limit {
			n = limit
			for !utf8.RuneStart(buf[n]) {
				n--
			}
		}
		text += "\n" + string(buf[:n])
	}

	body := appendString([]byte(`{"chat_id":`), chat)
	body = appendString(append(body, `,"text":`...), text)
	body = append(body, `,"link_preview_options":{"is_disabled":true}}`...)
	if !sdk.Header("Content-Type", "application/json") {
		return sdk.Failed
	}
	status, _ := sdk.HTTP(sdk.POST, "https://api.telegram.org/bot"+token+"/sendMessage", body, nil)
	switch {
	case status == 429:
		return sdk.Retry
	case status >= 200 && status < 300:
		return sdk.OK
	default:
		return sdk.Failed
	}
}

// Only two UTF-8 strings need encoding. Pulling in encoding/json and its
// reflection support exceeds the sandbox's code budget.
func appendString(dst []byte, value string) []byte {
	const hex = "0123456789abcdef"
	dst = append(dst, '"')
	for i := range len(value) {
		c := value[i]
		switch {
		case c < 0x20:
			dst = append(dst, '\\', 'u', '0', '0', hex[c>>4], hex[c&15])
		case c == '"' || c == '\\':
			dst = append(dst, '\\', c)
		default:
			dst = append(dst, c)
		}
	}
	return append(dst, '"')
}
