package observability

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/cszmzh/qw-claw/internal/schema"
)

type fakeProvider struct {
	msg *schema.Message
	err error
}

func (p fakeProvider) Generate(context.Context, []schema.Message, []schema.ToolDefinition) (*schema.Message, error) {
	return p.msg, p.err
}

type fakeRecorder struct{ bill Bill }

func (r *fakeRecorder) RecordUsage(promptTokens, completionTokens int, costCNY float64) Bill {
	r.bill.PromptTokens += promptTokens
	r.bill.CompletionTokens += completionTokens
	r.bill.CostCNY += costCNY
	return r.bill
}

func withPrice(t *testing.T, model string, input, output float64) {
	old := PricingModel
	PricingModel = map[string]struct {
		InputPrice  float64
		OutputPrice float64
	}{model: {InputPrice: input, OutputPrice: output}}
	t.Cleanup(func() { PricingModel = old })
}

func TestCostTrackerRecordsUsage(t *testing.T) {
	withPrice(t, "m", 2, 8)
	next := fakeProvider{msg: &schema.Message{Role: schema.RoleAssistant, Usage: &schema.Usage{PromptTokens: 1000, CompletionTokens: 500}}}
	rec := &fakeRecorder{}
	ctx := WithRecorder(context.Background(), rec)

	tracker := NewCostTracker(next, "m")
	for range 2 {
		if _, err := tracker.Generate(ctx, nil, nil); err != nil {
			t.Fatal(err)
		}
	}

	if rec.bill.PromptTokens != 2000 || rec.bill.CompletionTokens != 1000 {
		t.Fatalf("bill = %+v", rec.bill)
	}
	if want := 2 * (1000*2.0 + 500*8.0) / 1e6; math.Abs(rec.bill.CostCNY-want) > 1e-12 {
		t.Fatalf("cost = %v, want %v", rec.bill.CostCNY, want)
	}
}

func TestCostTrackerUnknownModelCountsTokensOnly(t *testing.T) {
	withPrice(t, "m", 2, 8)
	next := fakeProvider{msg: &schema.Message{Usage: &schema.Usage{PromptTokens: 10, CompletionTokens: 5}}}
	rec := &fakeRecorder{}

	if _, err := NewCostTracker(next, "other").Generate(WithRecorder(context.Background(), rec), nil, nil); err != nil {
		t.Fatal(err)
	}
	if rec.bill != (Bill{PromptTokens: 10, CompletionTokens: 5}) {
		t.Fatalf("bill = %+v", rec.bill)
	}
}

func TestCostTrackerWithoutUsageOrRecorder(t *testing.T) {
	rec := &fakeRecorder{}
	ctx := WithRecorder(context.Background(), rec)
	if _, err := NewCostTracker(fakeProvider{msg: &schema.Message{}}, "m").Generate(ctx, nil, nil); err != nil {
		t.Fatal(err)
	}
	if rec.bill != (Bill{}) {
		t.Fatalf("没有 Usage 不应记账: %+v", rec.bill)
	}

	next := fakeProvider{msg: &schema.Message{Usage: &schema.Usage{PromptTokens: 1}}}
	if _, err := NewCostTracker(next, "m").Generate(context.Background(), nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestCostTrackerPassesThroughError(t *testing.T) {
	want := errors.New("boom")
	rec := &fakeRecorder{}
	_, err := NewCostTracker(fakeProvider{err: want}, "m").Generate(WithRecorder(context.Background(), rec), nil, nil)
	if !errors.Is(err, want) {
		t.Fatalf("err = %v", err)
	}
	if rec.bill != (Bill{}) {
		t.Fatalf("失败调用不应记账: %+v", rec.bill)
	}
}
