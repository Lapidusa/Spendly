package handler

import (
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

type Finance struct {
	Log    *slog.Logger
	Client pb.LedgerServiceClient
}

type transaction struct {
	ID           string    `json:"id"`
	CategoryID   string    `json:"category_id"`
	CategoryName string    `json:"category_name"`
	Kind         string    `json:"kind"`
	Amount       int64     `json:"amount_minor"`
	Day          string    `json:"occurred_on"`
	Description  *string   `json:"description,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}
type budget struct {
	ID           string    `json:"id"`
	CategoryID   string    `json:"category_id"`
	CategoryName string    `json:"category_name"`
	Month        string    `json:"month"`
	Limit        int64     `json:"limit_minor"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func transactionDTO(t *pb.Transaction) (transaction, bool) {
	if t == nil || !t.CreatedAt.IsValid() {
		return transaction{}, false
	}
	var kind string
	switch t.Kind {
	case pb.TransactionKind_TRANSACTION_KIND_EXPENSE:
		kind = "expense"
	case pb.TransactionKind_TRANSACTION_KIND_INCOME:
		kind = "income"
	default:
		return transaction{}, false
	}
	return transaction{t.Id, t.CategoryId, t.CategoryName, kind, t.AmountMinor, t.OccurredOn, t.Description, t.CreatedAt.AsTime()}, true
}
func budgetDTO(b *pb.Budget) (budget, bool) {
	if b == nil || !b.CreatedAt.IsValid() || !b.UpdatedAt.IsValid() {
		return budget{}, false
	}
	return budget{b.Id, b.CategoryId, b.CategoryName, b.Month, b.LimitMinor, b.CreatedAt.AsTime(), b.UpdatedAt.AsTime()}, true
}

func calendar(value, layout string) bool {
	day, err := time.Parse(layout, value)
	return err == nil && day.Year() > 0 && (layout == "2006-01" || !day.IsZero())
}

func validName(s string) bool { return strings.TrimSpace(s) != "" && !strings.ContainsRune(s, 0) }

func (f Finance) CreateTransaction(w http.ResponseWriter, r *http.Request) {
	var in pb.CreateTransactionRequest
	var kind string
	if !readObject(f.Log, w, r, map[string]any{"category_name": &in.CategoryName, "kind": &kind, "occurred_on": &in.OccurredOn, "amount_minor": &in.AmountMinor, "description": &in.Description}) {
		return
	}
	switch kind {
	case "expense":
		in.Kind = pb.TransactionKind_TRANSACTION_KIND_EXPENSE
	case "income":
		in.Kind = pb.TransactionKind_TRANSACTION_KIND_INCOME
	default:
		invalid(f.Log, w, r)
		return
	}
	if !validName(in.CategoryName) || !calendar(in.OccurredOn, time.DateOnly) ||
		(in.Description != nil && (utf8.RuneCountInString(*in.Description) > 1000 || strings.ContainsRune(*in.Description, 0))) {
		invalid(f.Log, w, r)
		return
	}
	if keys := r.Header.Values("Idempotency-Key"); len(keys) > 0 {
		if _, ok := rpcmeta.ParseID(keys[0]); !ok || len(keys) != 1 {
			invalid(f.Log, w, r)
			return
		}
		in.IdempotencyKey = &keys[0]
	}
	result, err := f.Client.CreateTransaction(r.Context(), &in)
	if err != nil {
		response.GRPC(f.Log, w, r, err)
		return
	}
	item, ok := transactionDTO(result.GetTransaction())
	if !ok {
		response.GRPC(f.Log, w, r, rpcfault.Named("INTERNAL_ERROR").Err())
		return
	}
	status := http.StatusCreated
	if result.Replayed {
		status = http.StatusOK
	}
	response.JSON(f.Log, w, status, struct {
		transaction
		Replayed bool `json:"replayed"`
	}{item, result.Replayed})
}

func (f Finance) UpsertBudget(w http.ResponseWriter, r *http.Request) {
	var in pb.UpsertBudgetRequest
	if !readObject(f.Log, w, r, map[string]any{"category_name": &in.CategoryName, "month": &in.Month, "limit_minor": &in.LimitMinor}) {
		return
	}
	if !validName(in.CategoryName) || !calendar(in.Month, "2006-01") {
		invalid(f.Log, w, r)
		return
	}
	result, err := f.Client.UpsertBudget(r.Context(), &in)
	if err != nil {
		response.GRPC(f.Log, w, r, err)
		return
	}
	item, ok := budgetDTO(result.GetBudget())
	if !ok {
		response.GRPC(f.Log, w, r, rpcfault.Named("INTERNAL_ERROR").Err())
		return
	}
	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	response.JSON(f.Log, w, status, item)
}

func transactionQuery(r *http.Request) (*pb.ListTransactionsRequest, bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || r.ContentLength != 0 {
		return nil, false
	}
	in := &pb.ListTransactionsRequest{}
	for key, values := range q {
		v := values[0]
		if len(values) != 1 || v == "" || !utf8.ValidString(v) {
			return nil, false
		}
		switch key {
		case "from", "to":
			if !calendar(v, time.DateOnly) {
				return nil, false
			}
			if key == "from" {
				in.From = &v
			} else {
				in.To = &v
			}
		case "category_id":
			if _, ok := rpcmeta.ParseID(v); !ok {
				return nil, false
			}
			in.CategoryId = &v
		case "limit":
			n, err := strconv.ParseUint(v, 10, 8)
			if err != nil || n == 0 || n > 100 {
				return nil, false
			}
			limit := int32(n)
			in.Limit = &limit
		case "cursor":
			if len(v) > 256 {
				return nil, false
			}
			in.Cursor = &v
		default:
			return nil, false
		}
	}
	return in, in.From == nil || in.To == nil || *in.From <= *in.To
}

func (f Finance) ListTransactions(w http.ResponseWriter, r *http.Request) {
	in, ok := transactionQuery(r)
	if !ok {
		invalid(f.Log, w, r)
		return
	}
	result, err := f.Client.ListTransactions(r.Context(), in)
	if err != nil {
		response.GRPC(f.Log, w, r, err)
		return
	}
	if result == nil {
		response.GRPC(f.Log, w, r, rpcfault.Named("INTERNAL_ERROR").Err())
		return
	}
	items := make([]transaction, 0, len(result.GetItems()))
	for _, t := range result.GetItems() {
		item, ok := transactionDTO(t)
		if !ok {
			response.GRPC(f.Log, w, r, rpcfault.Named("INTERNAL_ERROR").Err())
			return
		}
		items = append(items, item)
	}
	response.JSON(f.Log, w, http.StatusOK, struct {
		Items []transaction `json:"items"`
		Next  *string       `json:"next_cursor"`
	}{items, result.NextCursor})
}

func (f Finance) ListBudgets(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || r.ContentLength != 0 || len(q) != 1 || len(q["month"]) != 1 || !calendar(q.Get("month"), "2006-01") {
		invalid(f.Log, w, r)
		return
	}
	result, err := f.Client.ListBudgets(r.Context(), &pb.ListBudgetsRequest{Month: q.Get("month")})
	if err != nil {
		response.GRPC(f.Log, w, r, err)
		return
	}
	if result == nil {
		response.GRPC(f.Log, w, r, rpcfault.Named("INTERNAL_ERROR").Err())
		return
	}
	items := make([]budget, 0, len(result.GetItems()))
	for _, b := range result.GetItems() {
		item, ok := budgetDTO(b)
		if !ok {
			response.GRPC(f.Log, w, r, rpcfault.Named("INTERNAL_ERROR").Err())
			return
		}
		items = append(items, item)
	}
	response.JSON(f.Log, w, http.StatusOK, struct {
		Items []budget `json:"items"`
	}{items})
}
