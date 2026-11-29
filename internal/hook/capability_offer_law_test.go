package hook

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"compound/internal/envelope"
)

type hlawOfferField struct {
	name    string
	text    string
	compact string
}

func hlawGenerateConstraint(c *hlawCase) envelope.CapabilityOfferConstraint {
	return envelope.CapabilityOfferConstraint{
		Kind:   c.pick("", "", "skill", "tool"),
		Ref:    c.pick(c.token(1, 8), c.token(20, 90)),
		Detail: c.pick("", "", c.token(1, 20)),
	}
}

func hlawGenerateOffer(c *hlawCase) envelope.CapabilityOffer {
	list := func() []envelope.CapabilityOfferConstraint {
		var values []envelope.CapabilityOfferConstraint
		for n := c.rng.IntN(4); n > 0; n-- {
			values = append(values, hlawGenerateConstraint(c))
		}
		return values
	}
	return envelope.CapabilityOffer{
		Ref:                   "capability://" + c.pick(c.token(1, 8), c.token(30, 120)),
		Kind:                  c.pick("skill", "tool", "service"),
		Name:                  c.pick(c.token(1, 10), c.token(20, 80)),
		Score:                 float64(c.rng.IntN(101)) / 100,
		Why:                   c.pick("", "", c.token(1, 20), c.token(50, 300)),
		Required:              list(),
		Conflicts:             list(),
		Harnesses:             list(),
		KnownMissedWhen:       list(),
		KnownFalseTriggeredBy: list(),
		Evidence:              list(),
		CostRiskNote:          c.pick("", "", c.token(1, 20), c.token(50, 300)),
	}
}

func hlawOfferText(prefix, s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return prefix + s
}

func hlawConstraintField(name string, values []envelope.CapabilityOfferConstraint, safetyCritical bool) hlawOfferField {
	field := hlawOfferField{name: name, text: capabilityConstraintSummary(name, values)}
	if safetyCritical && field.text != "" {
		field.compact = fmt.Sprintf(" %s=%d(omitted)", name, len(values))
	}
	return field
}

func hlawOfferFields(offer envelope.CapabilityOffer) []hlawOfferField {
	return []hlawOfferField{
		{name: "why", text: hlawOfferText(" why=", offer.Why)},
		hlawConstraintField("conflicts", offer.Conflicts, true),
		hlawConstraintField("required", offer.Required, true),
		hlawConstraintField("harnesses", offer.Harnesses, false),
		hlawConstraintField("missed_when", offer.KnownMissedWhen, false),
		hlawConstraintField("false_triggered_by", offer.KnownFalseTriggeredBy, false),
		hlawConstraintField("evidence", offer.Evidence, false),
		{name: "note", text: hlawOfferText(" note=", offer.CostRiskNote)},
	}
}

func hlawOfferBudget(c *hlawCase, head string, fields []hlawOfferField) int {
	whole := utf8.RuneCountInString(head)
	for _, field := range fields {
		whole += utf8.RuneCountInString(field.text)
	}
	switch c.rng.IntN(5) {
	case 0:
		return max(0, utf8.RuneCountInString(head)+c.rng.IntN(5)-2)
	case 1:
		return max(0, whole+c.rng.IntN(5)-2)
	case 2:
		fixed := []int{0, 1, 20, 40, 60, 100, 150, 200, 240, 300, 375, 500, 750, 1500}
		return fixed[c.rng.IntN(len(fixed))]
	default:
		return c.rng.IntN(1501)
	}
}

func TestLaw_CapabilityOffer_WholeFieldsOnlyAndEveryDroppedFieldIsNamed(t *testing.T) {
	c := hlawStart(t)
	for i := 0; i < c.iterations(4000); i++ {
		offer := hlawGenerateOffer(c)
		fields := hlawOfferFields(offer)
		head := fmt.Sprintf("- `%s` kind=%s name=%s score=%.2f", offer.Ref, offer.Kind, offer.Name, offer.Score)
		budget := hlawOfferBudget(c, head, fields)
		line, dropped := renderCapabilityOffer(offer, budget)
		if utf8.RuneCountInString(head) > budget {
			if line != "" || len(dropped) != 0 {
				c.fatalf("budget=%d: the head alone is %d runes but the offer rendered %q with dropped %v", budget, utf8.RuneCountInString(head), line, dropped)
			}
			continue
		}
		if !strings.HasPrefix(line, head) {
			c.fatalf("budget=%d: the offer line does not carry its whole head; line=%q head=%q", budget, line, head)
		}
		if runes := utf8.RuneCountInString(line); runes > budget {
			c.fatalf("budget=%d: the offer line is %d runes; line=%q", budget, runes, line)
		}
		var missing []string
		position := len(head)
		for _, field := range fields {
			if field.text == "" {
				continue
			}
			switch {
			case strings.HasPrefix(line[position:], field.text):
				position += len(field.text)
			case field.compact != "" && strings.HasPrefix(line[position:], field.compact):
				position += len(field.compact)
			default:
				missing = append(missing, field.name)
				if field.compact != "" && utf8.RuneCountInString(line[:position])+utf8.RuneCountInString(field.compact) <= budget {
					c.fatalf("budget=%d: the %s count %q would fit after %q but the field was dropped whole; line=%q", budget, field.name, field.compact, line[:position], line)
				}
			}
		}
		if position != len(line) {
			c.fatalf("budget=%d: the offer line carries text that is not a whole field: %q; line=%q", budget, line[position:], line)
		}
		if strings.Join(dropped, ",") != strings.Join(missing, ",") {
			c.fatalf("budget=%d: dropped=%v but the fields absent from the line are %v; line=%q", budget, dropped, missing, line)
		}
	}
}
