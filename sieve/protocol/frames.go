package protocol

// Channel names a WebSocket wire. The workspace channel is bound to the app
// window and carries many tenants' traffic plus server-initiated broadcasts;
// "session" names domain.Session state under /api/session/*, never this channel.
type Channel string

const (
	ChannelWorkspace Channel = "workspace" // GET /api/ws/workspace
)

// WSSubprotocol is the subprotocol a dial on the wire negotiates, and the
// server selects it on every accepted upgrade.
//
// It is half of a credential, not decoration. The wire rides the loopback
// listener — WebKitGTK cannot carry an upgrade over the app's custom scheme —
// and any local process can reach that listener, so an upgrade must prove it
// comes from the shell this run served. The browser WebSocket API cannot set a
// request header, so the proof rides the one list it can send: a client offers
// this word FIRST and the run's token SECOND. The server answers with this word
// alone, so the token appears in no response header.
const WSSubprotocol = "sieve.v1"

// Direction is which way a frame travels.
type Direction string

const (
	Inbound  Direction = "inbound"  // client → server
	Outbound Direction = "outbound" // server → client
)

// Frame type words. Every frame carries its type in the `type` field, and Go
// spells one only through these constants — a literal is how a wire word drifts
// out of the Registry.
const (
	TypePing = "ping"
	TypePong = "pong"

	// Workspace channel, client → server.
	TypeFeatureControl = "feature-control"
	TypeCommand        = "command"
	TypeCommandCancel  = "command-cancel"
	TypeMentionQuery   = "mention-query"
	TypeMentionResolve = "mention-resolve"
	TypeSessionScroll  = "session-scroll"
	TypeSpellIgnore    = "spell-ignore"
	TypeSpellLearn     = "spell-learn"
	TypeInkPageDrawn   = "ink-page-drawn"
	TypeDraftPaste     = "draft-paste"

	// Workspace channel, server → client.
	TypeError            = "error"
	TypeCommandResult    = "command-result"
	TypeMentionResult    = "mention-result"
	TypeMentionResolved  = "mention-resolved"
	TypeInvalidate       = "invalidate"
	TypeJobsChanged      = "jobs-changed"
	TypeContainerDeleted = "container-deleted"
	TypeContainerUpdated = "container-updated"
	TypeSessionUpdated   = "session-updated"
	TypeInkDrawPage      = "ink-draw-page"
	TypeDraftPasted      = "draft-pasted"
)

// Topic is what an invalidate frame invalidates — the subject a view refetches
// when it hears one. Topics are DATA on a single frame type, deliberately: a new
// subject to invalidate is a new constant here, never a new frame type, so the
// vocabulary the two sides must agree on stays fixed. A change to a stored
// container (a document, a chat, a notebook) is never a topic: it is a
// container-updated or container-deleted frame.
type Topic string

const (
	TopicPrompts  Topic = "prompts"  // the prompt library changed, or the prompts panel was shown or hidden
	TopicSettings Topic = "settings" // the settings were written
	TopicLibrary  Topic = "library"  // the open library changed
	TopicFolders  Topic = "folders"  // a folder of the Library was made, renamed or deleted
	TopicAssets   Topic = "assets"   // a file a container keeps beside it was added, changed or deleted
	TopicInk      Topic = "ink"      // the ink link, its session's numbers, what a tablet offers, a sync's progress or the Live view changed
)

// PingFrame is a liveness probe, answered with a PongFrame.
type PingFrame struct {
	Type string `json:"type"`
}

// PongFrame answers a PingFrame.
type PongFrame struct {
	Type string `json:"type"`
}

// NewPongFrame builds the liveness reply.
func NewPongFrame() PongFrame { return PongFrame{Type: TypePong} }

// FeatureControlFrame switches one text-service feature on or off, and says what
// it is to work with. It is the WHOLE lifecycle grammar for every producer that
// reads the text substrate — present and future — so a new feature is a new
// registered inspector and a new word in Feature, never a new frame type.
//
// On the workspace wire it speaks for a feature that has one answer for the
// whole app (spelling, which is persisted).
//
// Parameters is the feature's own business — a search term, a case flag, an
// imperative like replace-all — carried and never read by the framework, so a
// feature's options cost the wire nothing.
type FeatureControlFrame struct {
	Type       string         `json:"type"`
	Feature    string         `json:"feature" doc:"which producer this is about; a word from the registered feature vocabulary, refused when nothing serves it"`
	Enabled    bool           `json:"enabled" doc:"the state the feature is being put INTO, not a request to flip"`
	Parameters map[string]any `json:"parameters,omitempty" doc:"what the feature is to work with; interpreted by that feature alone"`
}

// ErrorFrame reports that an operation failed, in words meant for the user. It is
// uncorrelated: it answers no request. An unknown or unreadable inbound frame is
// answered with one.
type ErrorFrame struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// NewErrorFrame builds the failure notice.
func NewErrorFrame(message string) ErrorFrame {
	return ErrorFrame{Type: TypeError, Message: message}
}
