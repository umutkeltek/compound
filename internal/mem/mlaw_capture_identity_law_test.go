package mem

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"compound/internal/candidates"
)

var mlawCaptureLifecycleFields = []string{"id", "state", "reason", "adjudicated_by", "adjudicated_at", "adjudication_provenance", "adjudication_operation_key", "annotations", "created_at"}

var mlawCaptureEvidenceFields = []string{"entity", "predicate", "object", "observation_date", "confidence", "derivation", "provenance_lane", "claim_type", "canon_class", "qualifiers", "topic_refs", "tags", "salience", "expectation", "expires_at", "promotion_basis", "source_trace_ref", "evidence_refs", "snippet_hash", "visibility", "agent_promote_basis"}

var mlawCaptureProvenanceFields = []string{"provenance_lane", "source_trace_ref", "evidence_refs", "tags", "qualifiers", "observation_date", "snippet_hash", "promotion_basis", "salience", "topic_refs"}

func mlawCandidateField(t *testing.T, cand *Candidate, jsonName string) reflect.Value {
	t.Helper()
	value := reflect.ValueOf(cand).Elem()
	for i := 0; i < value.NumField(); i++ {
		if name := strings.Split(value.Type().Field(i).Tag.Get("json"), ",")[0]; name == jsonName {
			return value.Field(i)
		}
	}
	t.Fatalf("Candidate has no field with json name %q", jsonName)
	return reflect.Value{}
}

func mlawCheckCaptureFieldPartition(t *testing.T) {
	t.Helper()
	classified := map[string]bool{}
	for _, group := range [][]string{mlawCaptureLifecycleFields, mlawCaptureEvidenceFields} {
		for _, name := range group {
			if classified[name] {
				t.Fatalf("capture identity field %q is classified twice", name)
			}
			classified[name] = true
		}
	}
	candidateType := reflect.TypeOf(Candidate{})
	for i := 0; i < candidateType.NumField(); i++ {
		name := strings.Split(candidateType.Field(i).Tag.Get("json"), ",")[0]
		if !classified[name] {
			t.Fatalf("Candidate field %q is neither lifecycle nor evidence-bearing; classify it before the capture identity silently absorbs it", name)
		}
	}
}

func mlawGenerateCandidate(c *mlawCase) Candidate {
	c.t.Helper()
	var cand Candidate
	mlawFill(c, reflect.ValueOf(&cand).Elem(), 0)
	return cand
}

func mlawCloneCandidate(c *mlawCase, cand Candidate) Candidate {
	c.t.Helper()
	var out Candidate
	if err := json.Unmarshal([]byte(mlawJSON(c.t, cand)), &out); err != nil {
		c.t.Fatalf("clone candidate: %v", err)
	}
	return out
}

func mlawMutateField(c *mlawCase, v reflect.Value) {
	c.t.Helper()
	switch v.Kind() {
	case reflect.String:
		current := v.String()
		for {
			if next := c.text(); next != current {
				v.SetString(next)
				return
			}
		}
	case reflect.Float32, reflect.Float64:
		current := v.Float()
		for {
			if next := c.pickFloat(); next != current {
				v.SetFloat(next)
				return
			}
		}
	case reflect.Map:
		if v.IsNil() {
			v.Set(reflect.MakeMap(v.Type()))
		}
		key := "mutated"
		for v.MapIndex(reflect.ValueOf(key)).IsValid() {
			key = c.token(1, 8)
		}
		v.SetMapIndex(reflect.ValueOf(key), reflect.ValueOf(c.token(1, 8)))
	case reflect.Slice:
		elem := reflect.New(v.Type().Elem()).Elem()
		mlawFill(c, elem, 4)
		if elem.Kind() == reflect.String {
			elem.SetString("")
			for elem.String() == "" || mlawSliceHasString(v, elem.String()) {
				elem.SetString(c.token(1, 8))
			}
		}
		v.Set(reflect.Append(v, elem))
	case reflect.Pointer:
		if v.IsNil() {
			ptr := reflect.New(v.Type().Elem())
			mlawFill(c, ptr.Elem(), 3)
			for mlawJSON(c.t, ptr.Elem().Interface()) == mlawJSON(c.t, reflect.Zero(v.Type().Elem()).Interface()) {
				mlawFill(c, ptr.Elem(), 3)
			}
			v.Set(ptr)
			return
		}
		v.SetZero()
	default:
		c.fatalf("candidate field of kind %s has no mutation; extend the generator", v.Kind())
	}
}

func mlawSliceHasString(v reflect.Value, want string) bool {
	for i := 0; i < v.Len(); i++ {
		if v.Index(i).Kind() == reflect.String && v.Index(i).String() == want {
			return true
		}
	}
	return false
}

func mlawVaryCandidateField(c *mlawCase, cand Candidate, jsonName string) Candidate {
	c.t.Helper()
	varied := mlawCloneCandidate(c, cand)
	mlawMutateField(c, mlawCandidateField(c.t, &varied, jsonName))
	if mlawJSON(c.t, mlawCandidateField(c.t, &varied, jsonName).Interface()) == mlawJSON(c.t, mlawCandidateField(c.t, &cand, jsonName).Interface()) {
		c.fatalf("generator failed to change field %q: %s", jsonName, mlawJSON(c.t, cand))
	}
	return varied
}

func mlawGenerateIntakeCandidate(c *mlawCase) Candidate {
	c.t.Helper()
	var cand Candidate
	cand.Entity = c.token(1, 8)
	cand.Predicate = c.token(1, 8)
	cand.Object = c.text()
	cand.ObservationDate = c.text()
	cand.Confidence = c.pickFloat()
	cand.Derivation = c.pick(Derivations...)
	cand.ProvenanceLane = c.text()
	cand.ClaimType = c.pick(append([]string{""}, ClaimTypes...)...)
	cand.CanonClass = c.pick(append([]string{""}, CanonClasses...)...)
	cand.Qualifiers = map[string]string{}
	for i := 1 + c.rng.IntN(3); i > 0; i-- {
		cand.Qualifiers["k"+strconv.Itoa(c.rng.IntN(4))] = c.token(1, 6)
	}
	if c.rng.IntN(4) == 0 {
		cand.Qualifiers = nil
	}
	cand.TopicRefs = c.textTokens(1, 8)
	cand.Tags = c.textTokens(1, 8)
	cand.Salience = c.text()
	cand.ExpiresAt = ""
	cand.PromotionBasis = c.pick(append([]string{""}, candidates.PromotionBases()...)...)
	cand.SourceTraceRef = c.text()
	cand.EvidenceRefs = c.textTokens(1, 8)
	cand.SnippetHash = c.text()
	cand.Visibility = c.pick("operational", "ambient", "contextual", "private", "candidate")
	return cand
}

func mlawVaryIntakeProvenance(c *mlawCase, cand Candidate, jsonName string) Candidate {
	c.t.Helper()
	varied := mlawCloneCandidate(c, cand)
	switch jsonName {
	case "promotion_basis":
		mlawCandidateField(c.t, &varied, jsonName).SetString(c.pickOther(cand.PromotionBasis, append([]string{""}, candidates.PromotionBases()...)...))
	default:
		mlawMutateField(c, mlawCandidateField(c.t, &varied, jsonName))
	}
	if mlawJSON(c.t, mlawCandidateField(c.t, &varied, jsonName).Interface()) == mlawJSON(c.t, mlawCandidateField(c.t, &cand, jsonName).Interface()) {
		c.fatalf("generator failed to change intake field %q: %s", jsonName, mlawJSON(c.t, cand))
	}
	return varied
}

func TestLaw_Mem_CaptureIdentity_IsProvenanceScopedAndDeterministic(t *testing.T) {
	c := mlawStart(t)
	mlawCheckCaptureFieldPartition(t)
	clock := mlawLawClock()
	for i := 0; i < c.iterations(80); i++ {
		cand := mlawGenerateCandidate(c)
		at := clock.Add(time.Duration(c.rng.Int64N(1_000_000)) * time.Microsecond)
		id, err := captureCandidateID(cand, at)
		if err != nil {
			c.fatalf("derive capture id: %v\n candidate=%s", err, mlawJSON(t, cand))
		}
		if !strings.HasPrefix(id, "cand_") || id == mlawBlankCandidateID(cand, at) {
			c.fatalf("capture id %q is not a content-derived candidate id", id)
		}
		repeats := 2
		if len(cand.Qualifiers) >= 2 {
			repeats = 24
		}
		for r := 1; r < repeats; r++ {
			if again, err := captureCandidateID(cand, at); err != nil || again != id {
				c.fatalf("the same candidate at %s derived two capture ids: %q and %q (err=%v)\n candidate=%s", at, id, again, err, mlawJSON(t, cand))
			}
		}
		for _, name := range mlawCaptureLifecycleFields {
			if other, err := captureCandidateID(mlawVaryCandidateField(c, cand, name), at); err != nil || other != id {
				c.fatalf("lifecycle field %q moved the capture id of the same observation: %q became %q (err=%v)\n candidate=%s", name, id, other, err, mlawJSON(t, cand))
			}
		}
		for _, name := range mlawCaptureEvidenceFields {
			if other, err := captureCandidateID(mlawVaryCandidateField(c, cand, name), at); err != nil || other == id {
				c.fatalf("a different %q gave two separate observations one capture id %q (err=%v)\n candidate=%s", name, id, err, mlawJSON(t, cand))
			}
		}
		if other, err := captureCandidateID(cand, at.Add(time.Nanosecond)); err != nil || other == id {
			c.fatalf("the same observation one nanosecond later kept the capture id %q (err=%v)", id, err)
		}
		for _, name := range []string{"qualifiers", "topic_refs", "tags", "evidence_refs"} {
			emptied := mlawCloneCandidate(c, cand)
			field := mlawCandidateField(t, &emptied, name)
			field.SetZero()
			absent, err := captureCandidateID(emptied, at)
			if field.Kind() == reflect.Map {
				field.Set(reflect.MakeMap(field.Type()))
			} else {
				field.Set(reflect.MakeSlice(field.Type(), 0, 0))
			}
			empty, err := captureCandidateID(emptied, at)
			if err != nil || absent != empty {
				c.fatalf("an absent %q and an empty one are the same meaning but derived %q and %q (err=%v)\n candidate=%s", name, absent, empty, err, mlawJSON(t, cand))
			}
		}
	}
	mlawCheckCaptureDoor(c)
}

func mlawBlankCandidateID(cand Candidate, at time.Time) string {
	blank, _ := captureCandidateID(Candidate{}, at)
	return blank
}

func mlawCheckCaptureDoor(c *mlawCase) {
	t := c.t
	for i := 0; i < c.iterations(25); i++ {
		home := t.TempDir()
		s, err := Open(home)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		at := mlawLawClock()
		cand := mlawGenerateIntakeCandidate(c)
		out, err := s.Capture([]Candidate{cand}, at)
		if err != nil {
			c.fatalf("capture refused a generated intake candidate: %v\n candidate=%s", err, mlawJSON(t, cand))
		}
		if len(out) != 1 {
			c.fatalf("a first capture of a fresh candidate created %d rows, want 1\n candidate=%s", len(out), mlawJSON(t, cand))
		}
		baseID := out[0].ID
		basePath := filepath.Join(s.candDir(), baseID+".json")
		baseBytes := mlawReadFileBytes(t, basePath)
		for _, name := range mlawCaptureProvenanceFields {
			twin := mlawVaryIntakeProvenance(c, cand, name)
			out, err := s.Capture([]Candidate{twin}, at)
			if err != nil {
				c.fatalf("capture refused a candidate differing only in %q: %v\n candidate=%s", name, err, mlawJSON(t, twin))
			}
			if len(out) != 1 || out[0].ID == baseID {
				c.fatalf("a second observation at %s differing only in %q did not land as its own candidate: created=%d\n first=%s\n second=%s", at, name, len(out), mlawJSON(t, cand), mlawJSON(t, twin))
			}
			storedBase, err := s.getCandidate(baseID)
			if err != nil {
				c.fatalf("read first candidate: %v", err)
			}
			storedTwin, err := s.getCandidate(out[0].ID)
			if err != nil {
				c.fatalf("read second candidate: %v", err)
			}
			if mlawJSON(t, mlawCandidateField(t, &storedBase, name).Interface()) == mlawJSON(t, mlawCandidateField(t, &storedTwin, name).Interface()) {
				c.fatalf("the stored twins share one %q: the intake door dropped the differing provenance\n first=%s\n second=%s", name, mlawJSON(t, storedBase), mlawJSON(t, storedTwin))
			}
		}
		before := mlawTreeDigest(t, home)
		out, err = s.Capture([]Candidate{cand}, at)
		if err != nil {
			c.fatalf("repeat capture: %v", err)
		}
		if len(out) != 0 {
			c.fatalf("capturing the same observation again at %s created %d more rows", at, len(out))
		}
		if diff := mlawTreeDiff(before, mlawTreeDigest(t, home)); len(diff) > 0 {
			c.fatalf("a repeated capture of the same observation at the same instant changed stored bytes: %v", diff)
		}
		out, err = s.Capture([]Candidate{cand}, at.Add(time.Nanosecond))
		if err != nil {
			c.fatalf("later capture: %v", err)
		}
		if len(out) != 1 || out[0].ID == baseID {
			c.fatalf("the same observation one nanosecond later did not land as a new candidate: created=%d", len(out))
		}
		if string(baseBytes) != string(mlawReadFileBytes(t, basePath)) {
			c.fatalf("a later observation rewrote the earlier candidate %s", baseID)
		}
	}
}
