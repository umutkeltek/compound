package product

import "os"

type reportInventory struct {
	home       string
	signals    map[string][]Signal
	hypotheses map[string][]HypothesisCandidate
	signalRows map[string]int
}

func loadReportInventory(home string) (*reportInventory, error) {
	signals, err := loadSignals(home)
	if err != nil {
		return nil, err
	}
	hypotheses, err := loadHypotheses(home)
	if err != nil {
		return nil, err
	}
	inventory := &reportInventory{
		home:       home,
		signals:    make(map[string][]Signal),
		hypotheses: make(map[string][]HypothesisCandidate),
		signalRows: signalSpellingRows(signals),
	}
	for _, signal := range signals {
		id := signal.ProductID
		inventory.signals[id] = append(inventory.signals[id], signal)
	}
	for _, hypothesis := range hypotheses {
		id := hypothesis.ProductID
		inventory.hypotheses[id] = append(inventory.hypotheses[id], hypothesis)
	}
	return inventory, nil
}

func (inventory *reportInventory) timeline(id string) (Timeline, error) {
	return completeTimeline(inventory.home, Timeline{
		ProductID:  id,
		Signals:    inventory.signals[id],
		Hypotheses: inventory.hypotheses[id],
	})
}

func (inventory *reportInventory) sameHome(other string) bool {
	if inventory.home == other {
		return true
	}
	root, err := os.Stat(inventory.home)
	if err != nil {
		return false
	}
	otherRoot, err := os.Stat(other)
	return err == nil && os.SameFile(root, otherRoot)
}
