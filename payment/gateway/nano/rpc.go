package nano

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

const (
	// Unreceived blocks read at once; a full page without the amount is an error, never "unpaid".
	receivableCount = 1000
	historyPage     = 100
	// History pages read per query (newest first), so a busy account is searched 1,000 blocks deep.
	historyPages     = 10
	maxResponseBytes = 1 << 20
)

var (
	hashRe     = regexp.MustCompile(`^[0-9A-Fa-f]{64}$`)
	httpClient = &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
)

// checkRpcURL accepts an HTTPS node, or plain HTTP to a node on this machine.
func checkRpcURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return errors.New("rpc_url must be a node URL such as https://node.example/api")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	host := parsed.Hostname()
	if ip := net.ParseIP(host); parsed.Scheme == "http" && (host == "localhost" || (ip != nil && ip.IsLoopback())) {
		return nil
	}
	return errors.New("rpc_url must use https (plain http only for a node on localhost)")
}

func nodeCall(rpcURL string, body map[string]string) (map[string]json.RawMessage, error) {
	payload, _ := json.Marshal(body)
	request, err := http.NewRequest(http.MethodPost, rpcURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("nano node answered HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResponseBytes {
		return nil, errors.New("nano node response is too large")
	}
	var record map[string]json.RawMessage
	if err := json.Unmarshal(data, &record); err != nil || record == nil {
		return nil, errors.New("nano node response is not a JSON object")
	}
	if rawError, ok := record["error"]; ok {
		var message string
		_ = json.Unmarshal(rawError, &message)
		// A new account has no blocks yet; every other error is a node failure.
		if message == "Account not found" {
			return map[string]json.RawMessage{}, nil
		}
		return nil, fmt.Errorf("nano node error: %s", message)
	}
	return record, nil
}

type historyEntry struct {
	Type      string `json:"type"`
	Amount    string `json:"amount"`
	Hash      string `json:"hash"`
	Confirmed string `json:"confirmed"`
}

// findPayment returns the hash of a confirmed block of exactly raw sent to address, received or not,
// or "" when there is none yet.
func findPayment(rpcURL string, address string, raw *big.Int) (string, error) {
	amount := raw.String()
	receivable, err := nodeCall(rpcURL, map[string]string{
		"action": "receivable", "account": address, "count": fmt.Sprint(receivableCount), "threshold": amount,
	})
	if err != nil {
		return "", err
	}
	// With a threshold the node answers {hash: amount}; it lists only confirmed blocks by default.
	// An account with nothing receivable answers "blocks": "".
	var blocks map[string]string
	if rawBlocks, ok := receivable["blocks"]; ok && json.Unmarshal(rawBlocks, &blocks) == nil {
		for hash, blockAmount := range blocks {
			if blockAmount == amount && hashRe.MatchString(hash) {
				return hash, nil
			}
		}
		if len(blocks) >= receivableCount {
			return "", errors.New("nano: a full page of receivable blocks without the order's amount")
		}
	}

	// Already received by the wallet: search the account history, newest first, page by page.
	head := ""
	for page := 0; page < historyPages; page++ {
		request := map[string]string{"action": "account_history", "account": address, "count": fmt.Sprint(historyPage)}
		if head != "" {
			request["head"] = head
		}
		history, err := nodeCall(rpcURL, request)
		if err != nil {
			return "", err
		}
		var entries []historyEntry
		if json.Unmarshal(history["history"], &entries) != nil {
			return "", nil
		}
		for _, entry := range entries {
			if entry.Type == "receive" && entry.Amount == amount && entry.Confirmed == "true" && hashRe.MatchString(entry.Hash) {
				return entry.Hash, nil
			}
		}
		var previous string
		if json.Unmarshal(history["previous"], &previous) != nil || !hashRe.MatchString(previous) {
			return "", nil
		}
		head = previous
	}
	return "", nil
}
