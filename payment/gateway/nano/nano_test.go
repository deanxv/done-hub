package nano

import (
	"done-hub/model"
	"done-hub/payment/types"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Real, checksum-valid mainnet addresses.
const (
	testAddress  = "nano_1ipx847tk8o46pwxt5qjdbncjqcbwcc1rrmqnkztrfjy5k7z4imsrata9est"
	otherAddress = "nano_3jrwstf4qqaxps36py6ripnhqpjbjrfu14apdedk37uj51oic4g94qcabf1i"
)

func xno(n int64) *big.Int { return new(big.Int).Mul(big.NewInt(n), rawPerXno) }

func testConfig(rpcURL string, overrides map[string]string) string {
	config := map[string]string{"address": testAddress, "rpc_url": rpcURL, "xno_price": "5"}
	for key, value := range overrides {
		config[key] = value
	}
	data, _ := json.Marshal(config)
	return string(data)
}

func TestAddressChecksum(t *testing.T) {
	for _, address := range []string{testAddress, otherAddress, strings.Replace(testAddress, "nano_", "xrb_", 1)} {
		if !IsAddress(address) {
			t.Errorf("%s should be valid", address)
		}
	}
	for _, address := range []string{
		testAddress[:len(testAddress)-1] + "u",              // checksum changed
		strings.Replace(testAddress, "nano_1", "nano_2", 1), // invalid first character
		testAddress[:len(testAddress)-1],                    // too short
		"bc1qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdq",
		"",
	} {
		if IsAddress(address) {
			t.Errorf("%q should be invalid", address)
		}
	}
}

func TestConfigIsCheckedWhenSaved(t *testing.T) {
	gateway := &Nano{}
	valid := &model.Payment{Config: testConfig("https://node.example/api", nil)}
	if err := gateway.CreatedPay("", valid); err != nil {
		t.Fatalf("valid config refused: %v", err)
	}
	for name, overrides := range map[string]map[string]string{
		"bad checksum":    {"address": testAddress[:len(testAddress)-1] + "u"},
		"plain http node": {"rpc_url": "http://node.example/api"},
		"credentials":     {"rpc_url": "https://user:pass@node.example/api"},
		"zero price":      {"xno_price": "0"},
		"negative price":  {"xno_price": "-1"},
		"exponent price":  {"xno_price": "1e3"},
		"trailing dot":    {"xno_price": "1."},
		"13 decimals":     {"xno_price": "0.0000000000001"},
	} {
		if err := gateway.CreatedPay("", &model.Payment{Config: testConfig("https://node.example/api", overrides)}); err == nil {
			t.Errorf("%s: config should be refused", name)
		}
	}
	for _, local := range []string{"http://127.0.0.1:7076", "http://localhost:7076", "http://[::1]:7076"} {
		if err := gateway.CreatedPay("", &model.Payment{Config: testConfig(local, nil)}); err != nil {
			t.Errorf("%s should be accepted: %v", local, err)
		}
	}
}

func TestOrderAmount(t *testing.T) {
	// 10.00 at 5 per XNO is exactly 2 XNO, plus a tag below 0.000001 XNO.
	first, err := OrderAmount(10, "5", "T1")
	if err != nil {
		t.Fatal(err)
	}
	if first.Cmp(xno(2)) <= 0 || first.Cmp(new(big.Int).Add(xno(2), tagSpace)) >= 0 {
		t.Fatalf("amount %s is not 2 XNO plus a tag", first)
	}
	again, _ := OrderAmount(10, "5", "T1")
	if again.Cmp(first) != 0 {
		t.Fatal("the same order must always ask for the same amount")
	}
	second, _ := OrderAmount(10, "5", "T2")
	if second.Cmp(first) == 0 {
		t.Fatal("two orders at the same price must not ask for the same amount")
	}
	// 10.00 at 3 per XNO is 3.333... XNO: rounded up to 3.333334 XNO before the tag.
	uneven, _ := OrderAmount(10, "3", "T1")
	floor := new(big.Int).Mul(big.NewInt(3333334), tagSpace)
	if uneven.Cmp(floor) < 0 || uneven.Cmp(new(big.Int).Add(floor, tagSpace)) >= 0 {
		t.Fatalf("uneven amount %s", uneven)
	}
	// Two-decimal order amounts are read exactly: 0.29 at 0.29 per XNO is 1 XNO.
	exact, _ := OrderAmount(0.29, "0.29", "T1")
	if exact.Cmp(xno(1)) <= 0 || exact.Cmp(new(big.Int).Add(xno(1), tagSpace)) >= 0 {
		t.Fatalf("0.29 / 0.29 gave %s", exact)
	}
	for _, money := range []float64{0, -1, 0.001} {
		if _, err := OrderAmount(money, "5", "T1"); err == nil {
			t.Errorf("money %v should be refused", money)
		}
	}
}

func TestPayReturnsANanoURI(t *testing.T) {
	request, err := (&Nano{}).Pay(&types.PayConfig{TradeNo: "T1", Money: 10, Currency: model.CurrencyTypeCNY}, testConfig("https://node.example/api", nil))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := OrderAmount(10, "5", "T1")
	if request.Type != 2 || request.Data.URL != fmt.Sprintf("nano:%s?amount=%s", testAddress, raw) {
		t.Fatalf("unexpected pay request %+v", request)
	}
	if _, err := (&Nano{}).HandleCallback(nil, ""); err == nil {
		t.Fatal("a callback must never be accepted")
	}
}

// fakeNode answers receivable and account_history from the given functions and records every request.
type fakeNode struct {
	sync.Mutex
	calls      []map[string]string
	receivable func(map[string]string) any
	history    func(map[string]string) any
}

func (node *fakeNode) serve(t *testing.T) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("bad request body: %v", err)
		}
		node.Lock()
		node.calls = append(node.calls, body)
		node.Unlock()
		var reply any = map[string]any{"blocks": ""}
		if body["action"] == "receivable" && node.receivable != nil {
			reply = node.receivable(body)
		}
		if body["action"] == "account_history" {
			reply = map[string]any{"history": ""}
			if node.history != nil {
				reply = node.history(body)
			}
		}
		_ = json.NewEncoder(w).Encode(reply)
	}))
	t.Cleanup(server.Close)
	return server
}

func queryOrder(t *testing.T, node *fakeNode) (*types.PayNotify, error) {
	server := node.serve(t)
	order := &model.Order{TradeNo: "T1", OrderAmount: 10}
	return (&Nano{}).Query(order, testConfig(server.URL, nil))
}

func hash(n int) string { return fmt.Sprintf("%064X", n) }

func TestQueryFindsAConfirmedReceivableBlock(t *testing.T) {
	raw, _ := OrderAmount(10, "5", "T1")
	node := &fakeNode{receivable: func(map[string]string) any {
		return map[string]any{"blocks": map[string]string{hash(1): new(big.Int).Add(raw, big.NewInt(1)).String(), hash(2): raw.String()}}
	}}
	notify, err := queryOrder(t, node)
	if err != nil || notify == nil || notify.TradeNo != "T1" || notify.GatewayNo != hash(2) {
		t.Fatalf("notify %+v, err %v", notify, err)
	}
	want := map[string]string{"action": "receivable", "account": testAddress, "count": "1000", "threshold": raw.String()}
	if fmt.Sprint(node.calls[0]) != fmt.Sprint(want) {
		t.Fatalf("receivable request %v", node.calls[0])
	}
}

func TestQueryFindsAReceivedPaymentOnlyWhenConfirmed(t *testing.T) {
	raw, _ := OrderAmount(10, "5", "T1")
	entry := map[string]string{"type": "receive", "account": otherAddress, "amount": raw.String(), "hash": hash(7), "confirmed": "true"}
	sent := map[string]string{"type": "send", "amount": raw.String(), "hash": hash(8), "confirmed": "true"}
	notify, err := queryOrder(t, &fakeNode{history: func(map[string]string) any { return map[string]any{"history": []any{sent, entry}} }})
	if err != nil || notify == nil || notify.GatewayNo != hash(7) {
		t.Fatalf("notify %+v, err %v", notify, err)
	}
	unconfirmed := map[string]string{"type": "receive", "amount": raw.String(), "hash": hash(7), "confirmed": "false"}
	notify, err = queryOrder(t, &fakeNode{history: func(map[string]string) any { return map[string]any{"history": []any{unconfirmed}} }})
	if err != nil || notify != nil {
		t.Fatalf("an unconfirmed block must not pay the order: %+v %v", notify, err)
	}
}

func TestQueryLeavesTheOrderPending(t *testing.T) {
	raw, _ := OrderAmount(10, "5", "T1")
	otherOrder, _ := OrderAmount(10, "5", "T2")
	node := &fakeNode{
		receivable: func(map[string]string) any {
			return map[string]any{"blocks": map[string]string{hash(1): otherOrder.String()}}
		},
		history: func(map[string]string) any {
			return map[string]any{"history": []any{map[string]string{"type": "receive", "amount": new(big.Int).Sub(raw, big.NewInt(1)).String(), "hash": hash(2), "confirmed": "true"}}}
		},
	}
	if notify, err := queryOrder(t, node); err != nil || notify != nil {
		t.Fatalf("another amount must not pay the order: %+v %v", notify, err)
	}
	notFound := func(map[string]string) any { return map[string]string{"error": "Account not found"} }
	if notify, err := queryOrder(t, &fakeNode{receivable: notFound, history: notFound}); err != nil || notify != nil {
		t.Fatalf("a new account is simply unpaid: %+v %v", notify, err)
	}
}

func TestQueryReportsNodeFailures(t *testing.T) {
	failing := func(map[string]string) any { return map[string]string{"error": "Internal error"} }
	if _, err := queryOrder(t, &fakeNode{receivable: failing}); err == nil {
		t.Fatal("a node error must be reported, not read as unpaid")
	}
	raw, _ := OrderAmount(10, "5", "T1")
	full := map[string]string{}
	for i := 0; i < 1000; i++ {
		full[hash(i)] = new(big.Int).Add(raw, big.NewInt(int64(i+1))).String()
	}
	if _, err := queryOrder(t, &fakeNode{receivable: func(map[string]string) any { return map[string]any{"blocks": full} }}); err == nil {
		t.Fatal("a full page without the amount must be reported")
	}
	full[hash(5000)] = raw.String()
	if notify, err := queryOrder(t, &fakeNode{receivable: func(map[string]string) any { return map[string]any{"blocks": full} }}); err != nil || notify == nil {
		t.Fatalf("a full page with the amount pays the order: %+v %v", notify, err)
	}
}

func TestQueryPagesThroughHistory(t *testing.T) {
	raw, _ := OrderAmount(10, "5", "T1")
	page2 := hash(99)
	filler := make([]any, 100)
	for i := range filler {
		filler[i] = map[string]string{"type": "receive", "amount": "1", "hash": hash(i), "confirmed": "true"}
	}
	node := &fakeNode{history: func(body map[string]string) any {
		if body["head"] == page2 {
			return map[string]any{"history": []any{map[string]string{"type": "receive", "amount": raw.String(), "hash": hash(500), "confirmed": "true"}}}
		}
		return map[string]any{"history": filler, "previous": page2}
	}}
	notify, err := queryOrder(t, node)
	if err != nil || notify == nil || notify.GatewayNo != hash(500) {
		t.Fatalf("payment on page 2 not found: %+v %v", notify, err)
	}
	endless := &fakeNode{history: func(map[string]string) any { return map[string]any{"history": filler, "previous": page2} }}
	if notify, err := queryOrder(t, endless); err != nil || notify != nil || len(endless.calls) != 1+historyPages {
		t.Fatalf("history must be read at most %d pages deep: %d calls", historyPages, len(endless.calls))
	}
}
