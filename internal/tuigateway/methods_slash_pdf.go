package tuigateway

// Official slash.exec (methods_tools.py) and pdf.attach (methods_prompt.py) —
// session-missing guards (_sess_nowait / _sess_building → 4001). Live session
// paths land with session.create/resume.

func init() {
	Register("slash.exec", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})

	Register("pdf.attach", func(c Conn, rid any, params map[string]any) any {
		return Err(rid, 4001, "session not found")
	})
}
