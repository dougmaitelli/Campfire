package plugins

import (
	"strings"
	"unicode"
)

// Notice limits apply to guest text before the host adds attribution.
const (
	MaxNoticeTitleBytes = 128
	MaxNoticeBodyBytes  = 1024
)

// NoticeOutcome describes inbox publication, not execution or device delivery.
type NoticeOutcome string

// A successful run can create a notice or have it suppressed by inbox policy.
const (
	NoticeCreated     NoticeOutcome = "created"
	NoticeDuplicate   NoticeOutcome = "duplicate"
	NoticeRateLimited NoticeOutcome = "rate_limited"
)

// Notice contains only the plain text supplied by a plugin.
type Notice struct {
	Title string
	Body  string
}

// Valid requires nonblank, single-line display text in both fields.
func (n Notice) Valid() bool {
	return validNoticeText(n.Title, MaxNoticeTitleBytes) && validNoticeText(n.Body, MaxNoticeBodyBytes)
}

func validNoticeText(value string, maximum int) bool {
	return displayText(value, maximum) && !strings.ContainsAny(value, "\u2028\u2029") && strings.IndexFunc(value, func(r rune) bool {
		// Invisible marks can accompany visible text but cannot stand alone.
		return unicode.IsPrint(r) && !unicode.IsSpace(r) &&
			!unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
	}) >= 0
}
