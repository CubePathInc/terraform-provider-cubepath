package client

import (
	"context"
	"net/http"
	"regexp"
	"testing"
)

type headerRecorder struct{ keys []string }

func newHeaderClient(t *testing.T, body string) (*Client, *[]recordedRequest, *headerRecorder) {
	t.Helper()
	rec := &headerRecorder{}
	c, reqs := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		rec.keys = append(rec.keys, r.Header.Get("Idempotency-Key"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
	return c, reqs, rec
}

func TestListModelsParsesPrices(t *testing.T) {
	c, _, _ := newHeaderClient(t, `{"locations":[{"location_name":"us-mia-1","description":"Miami","models":[{
		"model_name":"c1.metal.plus","price":100,"setup":20,"discount_value":0.0,"discount_type":"fixed","stock_available":2,
		"prices":[
			{"period":"monthly","months":1,"price":100,"setup_fee":20,"monthly_equivalent":100,"discount_percent":0},
			{"period":"yearly","months":12,"price":1080,"setup_fee":20,"monthly_equivalent":90,"discount_percent":10}]}]}]}`)
	locs, err := c.Baremetal.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	prices := locs[0].Models[0].Prices
	if len(prices) != 2 {
		t.Fatalf("prices %+v", prices)
	}
	y := prices[1]
	if y.Period != "yearly" || y.Months != 12 || y.Price != 1080 || y.SetupFee != 20 || y.MonthlyEquivalent != 90 || y.DiscountPercent != 10 {
		t.Fatalf("yearly row %+v", y)
	}
}

func TestDeploySendsBillingPeriodAndPaymentMethod(t *testing.T) {
	c, reqs, rec := newHeaderClient(t, `{"detail":"ok","task_id":"t1"}`)
	_, err := c.Baremetal.Deploy(context.Background(), 7, &CreateBaremetalRequest{
		ModelName: "m", LocationName: "l", Hostname: "h", Password: "p",
		BillingPeriod: "quarterly", PaymentMethod: "card",
	})
	if err != nil {
		t.Fatal(err)
	}
	body := (*reqs)[0].Body
	if body["billing_period"] != "quarterly" || body["payment_method"] != "card" {
		t.Fatalf("body %v", body)
	}
	if _, ok := body["IdempotencyKey"]; ok {
		t.Fatalf("the key must not be in the body: %v", body)
	}
	if rec.keys[0] != "" {
		t.Fatalf("card order must not send Idempotency-Key, got %q", rec.keys[0])
	}
}

func TestDeployOmitsPeriodWhenUnset(t *testing.T) {
	c, reqs, _ := newHeaderClient(t, `{"detail":"ok","task_id":"t1"}`)
	if _, err := c.Baremetal.Deploy(context.Background(), 7, &CreateBaremetalRequest{ModelName: "m"}); err != nil {
		t.Fatal(err)
	}
	body := (*reqs)[0].Body
	if _, ok := body["billing_period"]; ok {
		t.Fatalf("body %v", body)
	}
	if _, ok := body["payment_method"]; ok {
		t.Fatalf("body %v", body)
	}
}

const bankAnswer = `{"detail":"Order received","status":"awaiting_payment","payment_method":"bank_transfer","task_id":42,
	"hostname":"h","model":"m","location":"us-mia-1","billing_period":"yearly","period_months":12,"setup_fee":20,
	"period_price":1080,"monthly_price":100,"addons_period":0,"addons_setup":0,"total":1100,"currency":"USD",
	"invoice_number":"INV-1","due_date":"2026-12-17","bank_info":{"iban":"ES00"}}`

func TestDeployBankTransferUsesGivenIdempotencyKey(t *testing.T) {
	c, reqs, rec := newHeaderClient(t, bankAnswer)
	res, err := c.Baremetal.Deploy(context.Background(), 7, &CreateBaremetalRequest{
		ModelName: "m", BillingPeriod: "yearly", PaymentMethod: "bank_transfer", IdempotencyKey: "my-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.keys[0] != "my-key" {
		t.Fatalf("Idempotency-Key %q", rec.keys[0])
	}
	if (*reqs)[0].Body["payment_method"] != "bank_transfer" {
		t.Fatalf("body %v", (*reqs)[0].Body)
	}
	if res.Status != "awaiting_payment" || res.TaskID != "42" || res.InvoiceNumber != "INV-1" || res.DueDate != "2026-12-17" ||
		res.Total != 1100 || res.Currency != "USD" || res.BillingPeriod != "yearly" || res.PeriodMonths != 12 ||
		res.SetupFee != 20 || res.PeriodPrice != 1080 || res.MonthlyPrice != 100 || res.BankInfo["iban"] != "ES00" {
		t.Fatalf("answer %+v", res)
	}
}

func TestDeployBankTransferGeneratesIdempotencyKey(t *testing.T) {
	c, _, rec := newHeaderClient(t, bankAnswer)
	for i := 0; i < 2; i++ {
		if _, err := c.Baremetal.Deploy(context.Background(), 7, &CreateBaremetalRequest{ModelName: "m", PaymentMethod: "bank_transfer"}); err != nil {
			t.Fatal(err)
		}
	}
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	for _, k := range rec.keys {
		if !uuid.MatchString(k) {
			t.Fatalf("generated key %q is not a UUID", k)
		}
	}
	if rec.keys[0] == rec.keys[1] {
		t.Fatalf("each call needs its own key, got %q twice", rec.keys[0])
	}
}

func TestTaskResponseAcceptsStringTaskID(t *testing.T) {
	c, _, _ := newHeaderClient(t, `{"detail":"ok","task_id":"t1","message":"m"}`)
	res, err := c.Baremetal.Deploy(context.Background(), 7, &CreateBaremetalRequest{ModelName: "m"})
	if err != nil || res.TaskID != "t1" || res.Message != "m" {
		t.Fatalf("%+v %v", res, err)
	}
}
