package cli

import "github.com/eomecon/xylem-gateway/internal/modelspec"

// WindowFor resolves the context window and max output for the model the user
// picked. Auto is not a real model, but the caller still has to be told a window:
// Claude Code assumes a large default for a name it does not recognise, and the
// gateway rejects a request that does not fit the routed model. So auto yields the
// smallest known window among the routable models — a lower bound every routing
// decision satisfies. Zero means nothing is known, and no window is written.
// Precedence for a concrete model: the gateway catalog entry > repo table > unknown.
func WindowFor(model string, models []ModelInfo) (ctx, out int, source string) {
	if model == "" || model == "auto" {
		for _, m := range models {
			if m.MaxContext > 0 && (ctx == 0 || m.MaxContext < ctx) {
				ctx = m.MaxContext
			}
		}
		if ctx > 0 {
			source = "auto-min"
		} else {
			source = "auto"
		}
		return ctx, 0, source
	}
	for _, m := range models {
		if m.Name == model || m.Ref() == model {
			ctx = m.MaxContext
			break
		}
	}
	spec, hasSpec := modelspec.Lookup(model)
	if ctx > 0 {
		source = "catalog"
	} else if hasSpec {
		ctx, source = spec.Input, "table"
	}
	if hasSpec {
		out = spec.Output
	}
	if ctx <= 0 {
		source = "unknown"
	}
	return ctx, out, source
}

// modelSupportsImage reports the table's verdict for an explicitly picked model;
// unknown names stay text-only rather than advertising an ability we can't back.
func modelSupportsImage(model string) bool {
	spec, ok := modelspec.Lookup(model)
	return ok && spec.Image
}
