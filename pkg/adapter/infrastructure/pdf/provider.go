package pdf

// Provider identifies which PDF renderer adapter to construct at startup.
type Provider string

const (
	// NoopProvider disables PDF rendering. RenderHTML returns
	// core/pdf.ErrUnavailable. Allowed in development and tests only;
	// production validation rejects it.
	NoopProvider Provider = "noop"

	// GotenbergProvider renders HTML through the dedicated Gotenberg Chromium
	// service. Chromium never runs inside the BNPL process.
	GotenbergProvider Provider = "gotenberg"
)
