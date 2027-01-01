// Package nano accepts Nano (XNO) payments with no payment gateway in between:
// the user pays the operator's own Nano address, and done-hub asks a Nano node
// whether the exact amount of the order has arrived. Every order asks for its own
// amount (the price plus a small tag derived from the trade number), so the
// amount alone identifies the order. No keys or seeds are stored.
package nano

import (
	"done-hub/model"
	"done-hub/payment/types"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
)

type Nano struct{}

type NanoConfig struct {
	Address  string `json:"address"`
	RpcURL   string `json:"rpc_url"`
	XnoPrice string `json:"xno_price"`
}

func (n *Nano) Name() string {
	return "Nano"
}

// Pay returns a nano: payment URI; the top-up dialog shows it as a QR code.
func (n *Nano) Pay(config *types.PayConfig, gatewayConfig string) (*types.PayRequest, error) {
	nanoConfig, err := parseConfig(gatewayConfig)
	if err != nil {
		return nil, err
	}
	raw, err := OrderAmount(config.Money, nanoConfig.XnoPrice, config.TradeNo)
	if err != nil {
		return nil, err
	}
	return &types.PayRequest{
		Type: 2,
		Data: types.PayRequestData{URL: PaymentURI(nanoConfig.Address, raw)},
	}, nil
}

// CreatedPay checks the configuration when the gateway is saved.
func (n *Nano) CreatedPay(_ string, gatewayConfig *model.Payment) error {
	_, err := parseConfig(gatewayConfig.Config)
	return err
}

// HandleCallback: Nano has no payment gateway, so nothing calls back; payments are found by Query.
func (n *Nano) HandleCallback(_ *gin.Context, _ string) (*types.PayNotify, error) {
	return nil, errors.New("nano payments have no callback")
}

// Query reports the order as paid once a confirmed block of its exact amount has reached the address.
func (n *Nano) Query(order *model.Order, gatewayConfig string) (*types.PayNotify, error) {
	nanoConfig, err := parseConfig(gatewayConfig)
	if err != nil {
		return nil, err
	}
	raw, err := OrderAmount(order.OrderAmount, nanoConfig.XnoPrice, order.TradeNo)
	if err != nil {
		return nil, err
	}
	hash, err := findPayment(nanoConfig.RpcURL, nanoConfig.Address, raw)
	if err != nil || hash == "" {
		return nil, err
	}
	return &types.PayNotify{TradeNo: order.TradeNo, GatewayNo: hash}, nil
}

func parseConfig(gatewayConfig string) (*NanoConfig, error) {
	var config NanoConfig
	if err := json.Unmarshal([]byte(gatewayConfig), &config); err != nil {
		return nil, fmt.Errorf("invalid nano config: %w", err)
	}
	config.Address = strings.TrimSpace(config.Address)
	config.RpcURL = strings.TrimSpace(config.RpcURL)
	config.XnoPrice = strings.TrimSpace(config.XnoPrice)
	if !IsAddress(config.Address) {
		return nil, errors.New("nano address is not valid")
	}
	if err := checkRpcURL(config.RpcURL); err != nil {
		return nil, err
	}
	if _, _, ok := parsePrice(config.XnoPrice); !ok {
		return nil, errors.New("xno_price must be a positive number with at most 12 decimals")
	}
	return &config, nil
}
