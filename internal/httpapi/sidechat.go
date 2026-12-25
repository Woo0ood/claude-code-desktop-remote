package httpapi

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"ccdr/internal/desktop"
)

const sideChatStartBudget = 35 * time.Second

// sideChatStartReply is what the start_btw_child script reports from Claude Desktop.
type sideChatStartReply struct {
	Status        string
	SessionID     string
	RefusalReason string
	Missing       string
}

// sideChats lists one session's side chats (btw child sessions), archived ones included.
func (a *ReadAPI) sideChats(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if !validControlID(id) {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	rows, err := a.viewAt(r.Context(), a.snapshot())
	if err != nil {
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, map[string]any{"ok": true, "sessions": sideChatsOf(rows, id)})
}

func sideChatsOf(rows []SlimSession, parentID string) []SlimSession {
	chat := make([]SlimSession, 0)
	for _, row := range rows {
		if row.SideChat && row.Parent != nil && row.Parent.ID == parentID {
			chat = append(chat, row)
		}
	}
	slices.SortFunc(chat, func(a, b SlimSession) int { return cmp.Compare(b.At, a.At) })
	return chat
}

// startSideChat opens a new side chat on this session through Claude Desktop (a btw child session).
func (a *ControlsAPI) startSideChat(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeControlBody(w, r)
	if !ok {
		return
	}
	if !validControlID(body.ID) {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	openedBy := body.OpenedBy
	if openedBy == "" {
		openedBy = "bare"
	}
	switch openedBy {
	case "question", "selection", "bare":
	default:
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sideChatStartBudget)
	defer cancel()
	var reply sideChatStartReply
	if err := a.writer.Write(ctx, "start_btw_child", &reply, body.ID, openedBy); err != nil {
		controlError(w, err)
		return
	}
	if reply.Missing != "" {
		controlError(w, &desktop.InterfaceUnavailable{Name: reply.Missing})
		return
	}
	switch reply.Status {
	case "started":
		if !validControlID(reply.SessionID) {
			apiError(w, http.StatusBadGateway, "SIDE_CHAT_FAILED")
			return
		}
		// Let the session store pick the new child up for the next side chats list.
		if a.view != nil && a.view.sessions != nil {
			_, _ = a.view.sessions.List(r.Context(), true)
		}
		writeDiscoveryJSON(w, http.StatusOK, map[string]any{"ok": true, "sessionId": reply.SessionID})
	case "refused":
		if a.view != nil && a.view.logger != nil {
			a.view.logger.Printf("side chat refused for %s: %s", body.ID, reply.RefusalReason)
		}
		apiError(w, http.StatusConflict, "SIDE_CHAT_REFUSED")
	case "disabled":
		apiError(w, http.StatusServiceUnavailable, "SIDE_CHAT_DISABLED")
	default:
		apiError(w, http.StatusBadGateway, "SIDE_CHAT_FAILED")
	}
}
