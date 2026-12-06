package tuigateway

// Official methods_shared_metrics.py desktop / slash / startup / update RPCs.
// Always return ok/recorded envelopes; event sinks are no-ops until metrics
// send is opted in (matches empty-home official behavior). Does not register
// shared_metrics.status/set (#72).

func init() {
	okTrue := func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"ok": true})
	}
	Register("shared_metrics.slash_command", okTrue)
	Register("shared_metrics.startup_latency", okTrue)
	Register("shared_metrics.update_run", okTrue)
	Register("shared_metrics.desktop_feature_use", okTrue)
	Register("shared_metrics.desktop_friction", okTrue)
	Register("shared_metrics.desktop_onboarding", okTrue)
	Register("shared_metrics.desktop_dislike", okTrue)

	recordedFalse := func(c Conn, rid any, params map[string]any) any {
		return OK(rid, map[string]any{"recorded": false})
	}
	Register("shared_metrics.desktop_daily", recordedFalse)
	Register("shared_metrics.desktop_long_frames", recordedFalse)
}
