package envelope

import (
	_ "embed"
	"encoding/json"
)

//go:embed work-close-outcomes.json
var workCloseOutcomesJSON string

var workCloseOutcomes = func() []string {
	var outcomes []string
	if err := json.Unmarshal([]byte(workCloseOutcomesJSON), &outcomes); err != nil {
		panic(err)
	}
	return outcomes
}()

func IsTerminalWorkState(state string) bool {
	return oneOf(state, workCloseOutcomes)
}
