package handler

import (
	"net/http"
	"net/url"
	"time"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

type budgetUsage struct {
	Budget      int64 `json:"budget_minor"`
	Remaining   int64 `json:"remaining_minor"`
	BasisPoints int64 `json:"budget_usage_basis_points"`
}
type monthSummary struct {
	Month   string       `json:"month"`
	Income  int64        `json:"income_minor"`
	Spent   int64        `json:"spent_minor"`
	Balance int64        `json:"balance_minor"`
	Budget  *budgetUsage `json:"budget"`
}
type categorySummary struct {
	ID     string         `json:"category_id"`
	Name   string         `json:"category_name"`
	Income int64          `json:"income_minor"`
	Spent  int64          `json:"spent_minor"`
	Share  int64          `json:"expense_share_basis_points"`
	Budget *budgetUsage   `json:"budget"`
	Months []monthSummary `json:"months"`
}
type summary struct {
	From       string            `json:"from"`
	To         string            `json:"to"`
	Income     int64             `json:"income_minor"`
	Expense    int64             `json:"expense_minor"`
	Balance    int64             `json:"balance_minor"`
	Budget     *budgetUsage      `json:"budget"`
	Categories []categorySummary `json:"categories"`
	Months     []monthSummary    `json:"months"`
}

func usageDTO(b *pb.BudgetUsage) *budgetUsage {
	if b == nil {
		return nil
	}
	return &budgetUsage{b.BudgetMinor, b.RemainingMinor, b.BudgetUsageBasisPoints}
}

func monthsDTO(src []*pb.MonthSummary) []monthSummary {
	out := make([]monthSummary, 0, len(src))
	for _, m := range src {
		out = append(out, monthSummary{m.Month, m.IncomeMinor, m.SpentMinor, m.BalanceMinor, usageDTO(m.Budget)})
	}
	return out
}

func reportQuery(r *http.Request) (*pb.GetSummaryRequest, bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || r.ContentLength != 0 || len(q) != 2 || len(q["from"]) != 1 || len(q["to"]) != 1 {
		return nil, false
	}
	in := &pb.GetSummaryRequest{From: q.Get("from"), To: q.Get("to")}
	// The zero time is a valid, explicitly supplied report boundary.
	for _, s := range []string{in.From, in.To} {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil || d.Year() < 1 {
			return nil, false
		}
	}
	return in, in.From <= in.To
}

func (f Finance) GetSummary(w http.ResponseWriter, r *http.Request) {
	in, ok := reportQuery(r)
	if !ok {
		invalid(f.Log, w, r)
		return
	}
	result, err := f.Client.GetSummary(r.Context(), in)
	if err != nil {
		response.GRPC(f.Log, w, r, err)
		return
	}
	if result == nil || result.From != in.From || result.To != in.To {
		response.GRPC(f.Log, w, r, rpcfault.Named("INTERNAL_ERROR").Err())
		return
	}
	out := summary{
		From: result.From, To: result.To, Income: result.IncomeMinor, Expense: result.ExpenseMinor,
		Balance: result.BalanceMinor, Budget: usageDTO(result.Budget), Months: monthsDTO(result.Months),
		Categories: make([]categorySummary, 0, len(result.Categories)),
	}
	for _, c := range result.Categories {
		out.Categories = append(out.Categories, categorySummary{
			ID: c.CategoryId, Name: c.CategoryName, Income: c.IncomeMinor, Spent: c.SpentMinor,
			Share: c.ExpenseShareBasisPoints, Budget: usageDTO(c.Budget), Months: monthsDTO(c.Months),
		})
	}
	response.JSON(f.Log, w, http.StatusOK, out)
}
