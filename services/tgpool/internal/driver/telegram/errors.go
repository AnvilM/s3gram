package telegram

import (
	"errors"
	"net/http"
	"strings"

	"project/tgpool/internal/registry"
)

// errClass says what a failed Bot API call proves about the entities it used.
type errClass int

const (
	// classTransient is a 5xx answer, a network error or an unparsable answer. It proves nothing and never changes health.
	classTransient errClass = iota
	// classRateLimited is a 429 answer: the bot must wait.
	classRateLimited
	// classBotUnauthorized is a 401 answer: Telegram refuses the token of the bot.
	classBotUnauthorized
	// classLinkForbidden is a 403 answer: the bot may not act in the chat.
	classLinkForbidden
	// classChatNotFound is a 400 answer that the chat does not exist for the bot.
	classChatNotFound
	// classSourceGone is a 400 answer that the message to forward does not exist.
	classSourceGone
	// classRequestError is any other answer that retrying cannot change and that proves nothing about an entity.
	classRequestError
)

// permanent reports whether the class marks the health of an entity.
func (c errClass) permanent() bool {
	return c == classBotUnauthorized || c == classLinkForbidden || c == classChatNotFound
}

// String returns the name of the class, as used in logs.
func (c errClass) String() string {
	switch c {
	case classTransient:
		return "transient"
	case classRateLimited:
		return "rate_limited"
	case classBotUnauthorized:
		return "bot_unauthorized"
	case classLinkForbidden:
		return "link_forbidden"
	case classChatNotFound:
		return "chat_not_found"
	case classSourceGone:
		return "source_gone"
	}
	return "request_error"
}

// reason is the health reason that a permanent class gives to the entity it marks.
func (c errClass) reason() string {
	switch c {
	case classBotUnauthorized:
		return registry.ReasonUnauthorized
	case classLinkForbidden:
		return registry.ReasonForbidden
	case classChatNotFound:
		return registry.ReasonChatNotFound
	}
	return ""
}

// actsInChat reports whether the operation is a call about a chat, so that a 403 or a missing chat
// says something about the link of the bot to that chat. A file read is not: it needs the bot only.
func actsInChat(op string) bool {
	switch op {
	case opSend, opForward, opDelete, opPin, opUnpin, opPinnedGet, opChatMember:
		return true
	}
	return false
}

// classify maps the error of a call of operation op to its class. The description is matched in lower case.
func classify(op string, err error) errClass {
	var ae *apiError
	if !errors.As(err, &ae) || ae.Unparsable {
		return classTransient
	}
	desc := strings.ToLower(ae.Description)
	switch {
	case ae.Code == http.StatusTooManyRequests:
		return classRateLimited
	case ae.Code == http.StatusUnauthorized:
		return classBotUnauthorized
	case ae.Code >= http.StatusInternalServerError:
		return classTransient
	case !actsInChat(op):
		return classRequestError
	case ae.Code == http.StatusForbidden:
		return classLinkForbidden
	case ae.Code != http.StatusBadRequest:
		return classRequestError
	case strings.Contains(desc, "chat not found"):
		return classChatNotFound
	case op == opForward && (strings.Contains(desc, "message to forward not found") || strings.Contains(desc, "message not found")):
		return classSourceGone
	}
	return classRequestError
}
