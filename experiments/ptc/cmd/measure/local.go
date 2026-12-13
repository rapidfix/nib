package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
)

var endpoint = flag.String("endpoint", "http://localhost:8080/v1/chat/completions", "trusted chat completions URL for live runs")

func complete(ctx context.Context, body []byte) (message, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, *endpoint, bytes.NewReader(body))
	if err != nil {
		return message{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return message{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return message{}, fmt.Errorf("LocalAI: %s", resp.Status)
	}
	var data struct{ Choices []struct{ Message message } }
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return message{}, err
	}
	if len(data.Choices) == 0 {
		return message{}, fmt.Errorf("no LocalAI choices")
	}
	return data.Choices[0].Message, nil
}
