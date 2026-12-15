package requesthandlers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"sieve/logger"
	"sieve/sieve/notebook"
	"sieve/sieve/protocol"
)

// InkPageDrawer is notebook.PageDrawer over the workspace wire: the workspace client asked draws the
// page and answers with its PNG.
type InkPageDrawer struct {
	requests *WorkspaceRequests
}

var _ notebook.PageDrawer = (*InkPageDrawer)(nil)

// NewInkPageDrawer draws pages through requests.
func NewInkPageDrawer(requests *WorkspaceRequests) *InkPageDrawer {
	return &InkPageDrawer{requests: requests}
}

// DrawPage asks a workspace client to draw page. No client connected wraps notebook.ErrNoDrawer; a
// client that does not answer in time is ErrNoWorkspaceAnswer.
func (d *InkPageDrawer) DrawPage(ctx context.Context, page notebook.PageDrawing) ([]byte, error) {
	var export protocol.InkPageExport
	if err := json.Unmarshal(page.Export, &export); err != nil {
		return nil, fmt.Errorf("reading the export of page %s: %w", page.Page, err)
	}
	answer, err := d.requests.Ask(ctx, func(id string) interface{} {
		return protocol.NewInkDrawPageFrame(id, page.Container, page.Page.String(), page.Key, page.Bounds.String(), export)
	})
	if errors.Is(err, ErrNoWorkspaceClient) {
		return nil, fmt.Errorf("%w: %w", notebook.ErrNoDrawer, err)
	}
	if err != nil {
		return nil, err
	}
	drawn, ok := answer.(protocol.InkPageDrawnFrame)
	if !ok {
		return nil, fmt.Errorf("the answer to %s is a %T", protocol.TypeInkDrawPage, answer)
	}
	if drawn.Error != "" {
		return nil, fmt.Errorf("the window could not draw the page: %s", drawn.Error)
	}
	return base64.StdEncoding.DecodeString(drawn.PNG)
}

// handleInkPageDrawn hands a drawn page to the request waiting for it.
func (h *WsHandler) handleInkPageDrawn(f inboundFrame) {
	var msg protocol.InkPageDrawnFrame
	if err := json.Unmarshal(f.raw, &msg); err != nil {
		h.refuse(f, protocol.TypeInkPageDrawn, err)
		return
	}
	if !h.broadcast.requests.answer(f.conn, msg.CorrelationID, msg) {
		logger.Warn("ws: a drawn page nothing is waiting for", "correlationId", msg.CorrelationID)
	}
}
