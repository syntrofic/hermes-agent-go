package tuigateway

import "testing"

func TestOracleTUISubagentList(t *testing.T) {
	replayOracleTUISuite(t, "tui_subagent_list", nil)
}
