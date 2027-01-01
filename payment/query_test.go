package payment

import (
	"done-hub/common/logger"
	"done-hub/model"
	"done-hub/payment/types"
	"errors"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// fakeQuerier is a callback-less gateway whose answer the test controls.
type fakeQuerier struct {
	paid    bool
	fail    bool
	queries int
}

func (f *fakeQuerier) Name() string { return "fake" }
func (f *fakeQuerier) Pay(*types.PayConfig, string) (*types.PayRequest, error) {
	return nil, errors.New("unused")
}
func (f *fakeQuerier) CreatedPay(string, *model.Payment) error { return nil }
func (f *fakeQuerier) HandleCallback(*gin.Context, string) (*types.PayNotify, error) {
	return nil, errors.New("no callback")
}
func (f *fakeQuerier) Query(order *model.Order, _ string) (*types.PayNotify, error) {
	f.queries++
	if f.fail {
		return nil, errors.New("node down")
	}
	if !f.paid {
		return nil, nil
	}
	return &types.PayNotify{TradeNo: order.TradeNo, GatewayNo: "HASH"}, nil
}

func setupQueryTest(t *testing.T) (*fakeQuerier, *model.Order) {
	t.Helper()
	if logger.Logger == nil {
		logger.Logger = zap.NewNop()
	}
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Order{}, &model.Payment{}, &model.Log{}, &model.UserGroup{}); err != nil {
		t.Fatal(err)
	}
	orig := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = orig })

	gateway := &fakeQuerier{}
	Gateways["fake-query"] = gateway
	t.Cleanup(func() { delete(Gateways, "fake-query") })
	lastQueried.Range(func(key, _ any) bool { lastQueried.Delete(key); return true })

	if err := db.Create(&model.User{Id: 1, Username: "u1", Quota: 100}).Error; err != nil {
		t.Fatal(err)
	}
	gatewayPayment := &model.Payment{Type: "fake-query", UUID: "fakeuuid", Name: "fake"}
	if err := db.Create(gatewayPayment).Error; err != nil {
		t.Fatal(err)
	}
	order := &model.Order{UserId: 1, GatewayId: gatewayPayment.ID, TradeNo: "T1", OrderAmount: 10, Quota: 500,
		Status: model.OrderStatusPending, CreatedAt: int(time.Now().Unix())}
	if err := db.Create(order).Error; err != nil {
		t.Fatal(err)
	}
	return gateway, order
}

func userQuota(t *testing.T) int {
	var user model.User
	if err := model.DB.First(&user, 1).Error; err != nil {
		t.Fatal(err)
	}
	return user.Quota
}

func TestQueryOrderCreditsAPaidOrderOnce(t *testing.T) {
	gateway, order := setupQueryTest(t)

	completed, err := QueryOrder(order, "")
	if err != nil || completed || userQuota(t) != 100 {
		t.Fatalf("an unpaid order must stay pending: %v %v quota %d", completed, err, userQuota(t))
	}
	// A poll within queryInterval does not ask the gateway again.
	if completed, _ := QueryOrder(order, ""); completed || gateway.queries != 1 {
		t.Fatalf("queried %d times", gateway.queries)
	}

	gateway.paid = true
	lastQueried.Delete("T1")
	completed, err = QueryOrder(order, "")
	if err != nil || !completed || userQuota(t) != 600 {
		t.Fatalf("a paid order must be credited: %v %v quota %d", completed, err, userQuota(t))
	}
	stored, _ := model.GetOrderByTradeNo("T1")
	if stored.Status != model.OrderStatusSuccess || stored.GatewayNo != "HASH" {
		t.Fatalf("order not completed: %+v", stored)
	}
	// The cron run and a late status poll find the order already completed and credit nothing more.
	QueryPendingOrders()
	if completed, _ := QueryOrder(stored, ""); completed || userQuota(t) != 600 {
		t.Fatalf("a completed order was credited again: quota %d", userQuota(t))
	}
	if completed, _ := completePaidOrder(order, &types.PayNotify{TradeNo: "T1", GatewayNo: "HASH"}, ""); completed || userQuota(t) != 600 {
		t.Fatalf("a second completion was credited: quota %d", userQuota(t))
	}
}

func TestQueryPendingOrdersCreditsAfterTheDialogClosed(t *testing.T) {
	gateway, _ := setupQueryTest(t)
	gateway.paid = true
	QueryPendingOrders()
	if userQuota(t) != 600 {
		t.Fatalf("cron did not credit the paid order: quota %d", userQuota(t))
	}
}

func TestQueryOrderSkipsOldOrdersAndReportsErrors(t *testing.T) {
	gateway, order := setupQueryTest(t)
	gateway.fail = true
	if _, err := QueryOrder(order, ""); err == nil {
		t.Fatal("a gateway error must be returned")
	}
	old := *order
	old.CreatedAt = int(time.Now().Add(-4 * time.Hour).Unix())
	gateway.fail, gateway.paid = false, true
	lastQueried.Delete("T1")
	if completed, _ := QueryOrder(&old, ""); completed || gateway.queries != 1 {
		t.Fatal("an order older than the query window must not be queried")
	}
	if orders, _ := model.GetPendingOrdersForGateways([]int{order.GatewayId}, time.Now().Add(time.Hour).Unix(), 10); len(orders) != 0 {
		t.Fatal("orders created before since must not be listed")
	}
}
