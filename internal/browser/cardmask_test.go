package browser

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

var cardFixtureReplacer = strings.NewReplacer(
	"<VISA_SPACED>", strings.TrimSpace(strings.Repeat("4242 ", 4)),
	"<VISA_DASHED>", strings.TrimSuffix(strings.Repeat("4242-", 4), "-"),
	"<VISA_BAD>", strings.Repeat("4242", 3)+"4241",
	"<VISA12>", strings.Repeat("4242", 3),
	"<VISA>", strings.Repeat("4242", 4),
	"<MC>", strings.Repeat("5555", 3)+"4444",
	"<AMEX_SPACED>", "3782 "+"822463 "+"10005",
	"<AMEX>", "37828224"+"6310005",
	"<DISC>", "6011"+strings.Repeat("1111", 2)+"1117",
	"<ORDER>", "4111"+"2222"+"3333"+"4444",
	"<REF_SPACED>", "1234 5678 "+"9012 3456",
	"<LONG20>", strings.Repeat("12345"+"67890", 2),
	"<REF>", "12345678"+"90123456",
	"<TS>", "1733777"+"777777",
	"<HASH>", "25855"+"25371"+"69628"+"3727",
	"<PHONE>", "+1 555 "+"010 0199",
	"<TRACK>", "1Z999AA1"+"0123456784",
)

func cardFixture(s string) string {
	return cardFixtureReplacer.Replace(s)
}

var filledCheckoutSnapshot = cardFixture(`--- AGENT_BROWSER_PAGE_CONTENT nonce=n1 origin=https://shop.example/checkout ---
- heading "Pay" [level=1, ref=e1]
- textbox "Card number" [ref=e2]: <VISA_SPACED>
    - StaticText "<VISA_SPACED>"
- textbox "Expiry (MM/YY)" [ref=e3]: 12/34
- textbox "CVC" [ref=e4]: 123
- textbox "ZIP" [ref=e5]: 90210
- textbox "Security code" [ref=e6]: 987
- combobox "Expiration month" [expanded=false, ref=e7]: 12
  - option "12" [selected, ref=e10]
- textbox "Name on card" [ref=e8]: Ada Example
- button "Pay $1,234.56" [ref=e9]
--- END_AGENT_BROWSER_PAGE_CONTENT nonce=n1 ---
`)

var pricePageSnapshot = cardFixture(`- heading "Your order" [level=1, ref=e1]
- paragraph: Order id <ORDER>
- paragraph: Total $1,234.56 (tax 98.76)
- paragraph: Tracking <TRACK> phone <PHONE>
- paragraph: Reference <REF_SPACED>
- textbox "Quantity" [ref=e2]: 12
- textbox "Coupon code" [ref=e3]: 123
- paragraph: Your trial expires 12/31/2026
`)

var headingWordsSnapshot = `- heading "Library export" [level=3, ref=e34]
- heading "Link expires soon" [level=2, ref=e35]
- heading "Expert mode" [level=4, ref=e36]
- heading "Security code help" [level=3, ref=e37]
- button "Export 12 files" [ref=e38]
`

var testCardSecrets = []string{cardFixture("<VISA_SPACED>"), cardFixture("<VISA>"), "12/34", ": 123", ": 987", `"12"`}

func assertNoCardValue(t *testing.T, out string) {
	t.Helper()
	for _, secret := range testCardSecrets {
		if strings.Contains(out, secret) {
			t.Fatalf("masked output still contains %q:\n%s", secret, out)
		}
	}
}

func TestMaskCardTextFilledCheckout(t *testing.T) {
	out, n := maskCardText(filledCheckoutSnapshot)
	assertNoCardValue(t, out)
	if n < 7 {
		t.Fatalf("masked %d values, want at least 7:\n%s", n, out)
	}
	for _, keep := range []string{`textbox "ZIP" [ref=e5]: 90210`, `textbox "Name on card" [ref=e8]: Ada Example`, `button "Pay $1,234.56"`, `textbox "Card number" [ref=e2]: [CARD-MASKED]`, `textbox "CVC" [ref=e4]: [CARD-MASKED]`, `option "[CARD-MASKED]" [selected, ref=e10]`, "nonce=n1"} {
		if !strings.Contains(out, keep) {
			t.Fatalf("output lost %q:\n%s", keep, out)
		}
	}
}

func TestMaskCardTextLeavesPricePage(t *testing.T) {
	if !luhnValid(cardFixture("<TS>")) {
		t.Fatal("timestamp fixture must pass Luhn so the first-digit rule is what keeps it")
	}
	if luhnValid(cardFixture("<ORDER>")) || luhnValid(cardFixture("<REF>")) {
		t.Fatal("fixture order id and reference must fail the Luhn check")
	}
	out, n := maskCardText(pricePageSnapshot)
	if n != 0 || out != pricePageSnapshot {
		t.Fatalf("price page changed (%d masks):\n%s", n, out)
	}
}

func TestMaskCardTextFreeTextNumbers(t *testing.T) {
	cases := map[string]string{
		cardFixture("Paid with <VISA_DASHED> exp 12/34 cvc 123"): "Paid with [CARD-MASKED] exp [CARD-MASKED] cvc [CARD-MASKED]",
		cardFixture("card <MC> on file"):                         "card [CARD-MASKED] on file",
		cardFixture("amex <AMEX_SPACED>."):                       "amex [CARD-MASKED].",
		"cvv: 4321, expiry=09/29":                                "cvv: [CARD-MASKED], expiry=[CARD-MASKED]",
		cardFixture("order <ORDER> for $42.00"):                  cardFixture("order <ORDER> for $42.00"),
		cardFixture("id abc<VISA>"):                              cardFixture("id abc<VISA>"),
		"Expires: 12/31/2026":                                    "Expires: 12/31/2026",
		cardFixture("at <TS> ms"):                                cardFixture("at <TS> ms"),
	}
	for in, want := range cases {
		if got, _ := maskCardText(in); got != want {
			t.Errorf("mask(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMaskCardTextJSONSnapshot(t *testing.T) {
	payload := map[string]any{
		"_boundary": map[string]any{"nonce": "n1"},
		"data": map[string]any{
			"lifecycle": map[string]any{"launchHash": json.Number(cardFixture("<HASH>"))},
			"refs":      map[string]any{"e2": map[string]any{"role": "textbox", "name": "Card number"}},
			"snapshot":  filledCheckoutSnapshot,
		},
		"error":   nil,
		"success": true,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), cardFixture(`\n- textbox \"Card number\" [ref=e2]: <VISA_SPACED>\n`)) {
		t.Fatalf("fixture is not JSON-escaped as expected: %s", raw)
	}
	out, n := maskCardText(string(raw) + "\n")
	if n == 0 {
		t.Fatal("JSON snapshot was not masked")
	}
	assertNoCardValue(t, out)
	if !json.Valid([]byte(out)) {
		t.Fatalf("masked JSON is not valid: %s", out)
	}
	if !strings.Contains(out, cardFixture(`"launchHash":<HASH>`)) {
		t.Fatalf("launchHash changed: %s", out)
	}
	dec := json.NewDecoder(strings.NewReader(out))
	dec.UseNumber()
	var back map[string]any
	if err := dec.Decode(&back); err != nil {
		t.Fatal(err)
	}
	snap := back["data"].(map[string]any)["snapshot"].(string)
	if !strings.Contains(snap, `textbox "Card number" [ref=e2]: [CARD-MASKED]`) || !strings.Contains(snap, `textbox "ZIP" [ref=e5]: 90210`) {
		t.Fatalf("decoded snapshot wrong:\n%s", snap)
	}
}

func TestMaskCardTextJSONValues(t *testing.T) {
	in := cardFixture(`{"success":true,"data":{"value":"<VISA_SPACED>","cvc":"123","exp_month":"12","cc-exp":"12/34","orderId":"<ORDER>","qty":12}}`)
	out, _ := maskCardText(in)
	assertNoCardValue(t, out)
	if !json.Valid([]byte(out)) || !strings.Contains(out, cardFixture(`"orderId":"<ORDER>"`)) || !strings.Contains(out, `"qty":12`) {
		t.Fatalf("unexpected JSON masking: %s", out)
	}
	pretty := cardFixture("{\n  \"cardNumber\": \"<VISA>\",\n  \"cvv\": \"123\",\n  \"total\": <VISA>\n}\n")
	out, _ = maskCardText(pretty)
	if strings.Contains(out, cardFixture(`"<VISA>"`)) || strings.Contains(out, `"123"`) || !strings.Contains(out, cardFixture(`"total": <VISA>`)) {
		t.Fatalf("unexpected pretty JSON masking:\n%s", out)
	}
}

func TestMaskCardTextHTML(t *testing.T) {
	in := cardFixture(`<input name="cardnumber" autocomplete="cc-number" value="<VISA>"><input autocomplete="cc-csc" value='123'><input id="exp" placeholder="MM / YY" value="12/34"><input name="zip" value="90210"><input autocomplete="cc-name" value="Ada Example">`)
	out, _ := maskCardText(in)
	assertNoCardValue(t, out)
	if strings.Contains(out, "'123'") || !strings.Contains(out, `value="90210"`) || !strings.Contains(out, `value="Ada Example"`) {
		t.Fatalf("unexpected HTML masking: %s", out)
	}
}

func TestMaskCardStreamKeepsFieldStateAcrossLines(t *testing.T) {
	var out bytes.Buffer
	n, err := maskCardStream(strings.NewReader(filledCheckoutSnapshot), &out)
	if err != nil {
		t.Fatal(err)
	}
	assertNoCardValue(t, out.String())
	if want, _ := maskCardText(filledCheckoutSnapshot); out.String() != want || n == 0 {
		t.Fatalf("stream output differs from text output:\n%s", out.String())
	}
}

func TestLuhnValid(t *testing.T) {
	for _, ok := range []string{cardFixture("<VISA>"), cardFixture("<MC>"), cardFixture("<AMEX>"), cardFixture("<DISC>")} {
		if !luhnValid(ok) {
			t.Errorf("%s should pass Luhn", ok)
		}
	}
	for _, bad := range []string{cardFixture("<VISA_BAD>"), cardFixture("<ORDER>"), cardFixture("<VISA12>"), cardFixture("<LONG20>")} {
		if luhnValid(bad) {
			t.Errorf("%s should fail Luhn", bad)
		}
	}
}

func TestMaskCardTextHeadingWordsAreNotTypedValues(t *testing.T) {
	out, n := maskCardText(headingWordsSnapshot)
	if n != 0 || out != headingWordsSnapshot {
		t.Fatalf("heading words read as card values (%d masks):\n%s", n, out)
	}
	if n := typedCardValues(headingWordsSnapshot); n != 0 {
		t.Fatalf("typedCardValues = %d, want 0", n)
	}
}
