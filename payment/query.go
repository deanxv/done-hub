package payment

import (
	"done-hub/common/logger"
	"done-hub/model"
	"done-hub/payment/types"
	"fmt"
	"sync"
	"time"
)

// PaymentQuerier is implemented by gateways that have no payment callback (Nano):
// a pending order is completed by asking the gateway whether it has been paid.
type PaymentQuerier interface {
	Query(order *model.Order, gatewayConfig string) (*types.PayNotify, error)
}

// Pending orders are closed after 3 hours (model.CloseUnfinishedOrder), so they are queried for that long.
const queryWindow = 3 * time.Hour

// An order is queried at most once per queryInterval, however often its status is polled.
const queryInterval = 10 * time.Second

var lastQueried sync.Map

func queryDue(tradeNo string, now time.Time) bool {
	if last, ok := lastQueried.Load(tradeNo); ok && now.Sub(last.(time.Time)) < queryInterval {
		return false
	}
	lastQueried.Store(tradeNo, now)
	return true
}

// QueryOrder asks a callback-less gateway whether a pending order has been paid and, if so,
// completes it exactly like a payment callback. It returns true when this call completed the order.
func QueryOrder(order *model.Order, clientIP string) (bool, error) {
	if order.Status != model.OrderStatusPending || time.Since(time.Unix(int64(order.CreatedAt), 0)) > queryWindow {
		return false, nil
	}
	gatewayPayment, err := model.GetPaymentByID(order.GatewayId)
	if err != nil {
		return false, err
	}
	querier, ok := Gateways[gatewayPayment.Type].(PaymentQuerier)
	if !ok || !queryDue(order.TradeNo, time.Now()) {
		return false, nil
	}
	payNotify, err := querier.Query(order, gatewayPayment.Config)
	if err != nil || payNotify == nil {
		return false, err
	}
	return completePaidOrder(order, payNotify, clientIP)
}

// completePaidOrder credits a paid order once (model.CompleteOrder only moves a pending order),
// then runs the same follow-ups as a payment callback.
func completePaidOrder(order *model.Order, payNotify *types.PayNotify, clientIP string) (bool, error) {
	completed, err := model.CompleteOrder(order.TradeNo, payNotify.GatewayNo, order.UserId, order.Quota)
	if err != nil || !completed {
		return false, err
	}
	lastQueried.Delete(order.TradeNo)
	if err := model.CheckAndUpgradeUserGroup(order.UserId, order.Quota); err != nil {
		logger.SysError(fmt.Sprintf("payment query failed to upgrade user group, trade_no: %s, error: %s", order.TradeNo, err.Error()))
	}
	model.RecordQuotaLog(order.UserId, model.LogTypeTopup, order.Quota, clientIP, fmt.Sprintf("在线充值成功，充值积分: %d，支付金额：%.2f %s", order.Quota, order.OrderAmount, order.OrderCurrency))
	if err := model.ProcessInviterReward(order.UserId, order.Quota, clientIP); err != nil {
		logger.SysError(fmt.Sprintf("payment query failed to process inviter reward, trade_no: %s, error: %s", order.TradeNo, err.Error()))
	}
	return true, nil
}

// QueryPendingOrders queries every pending order of a callback-less gateway, so an order paid after
// the user closed the payment dialog is still credited. It runs from cron.
func QueryPendingOrders() {
	var queryTypes []string
	for name, gateway := range Gateways {
		if _, ok := gateway.(PaymentQuerier); ok {
			queryTypes = append(queryTypes, name)
		}
	}
	if len(queryTypes) == 0 {
		return
	}
	payments, err := model.GetPaymentsByTypes(queryTypes)
	if err != nil {
		logger.SysError("payment query failed to list gateways: " + err.Error())
		return
	}
	gatewayIds := make([]int, 0, len(payments))
	for _, gatewayPayment := range payments {
		gatewayIds = append(gatewayIds, gatewayPayment.ID)
	}
	orders, err := model.GetPendingOrdersForGateways(gatewayIds, time.Now().Add(-queryWindow).Unix(), 200)
	if err != nil {
		logger.SysError("payment query failed to list pending orders: " + err.Error())
		return
	}
	for _, order := range orders {
		if _, err := QueryOrder(order, ""); err != nil {
			logger.SysError(fmt.Sprintf("payment query failed, trade_no: %s, error: %s", order.TradeNo, err.Error()))
		}
	}
}
