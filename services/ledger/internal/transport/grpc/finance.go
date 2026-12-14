package transportgrpc

import (
	"context"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

func (s *Server) owner(ctx context.Context) (uuid.UUID, error) {
	id, ok := rpcmeta.User(ctx)
	if !ok {
		return uuid.Nil, rpcfault.Named("UNAUTHENTICATED").Err()
	}
	if !s.ready() {
		return uuid.Nil, rpcfault.Named("SERVICE_UNAVAILABLE").Err()
	}
	return id, nil
}

func optionalID(value *string) (*uuid.UUID, error) {
	if value == nil {
		return nil, nil
	}
	id, ok := rpcmeta.ParseID(*value)
	if !ok {
		return nil, rpcfault.Named("VALIDATION_ERROR").Err()
	}
	return &id, nil
}
func optionalDay(value *string) (*time.Time, error) {
	if value == nil {
		return nil, nil
	}
	day, err := CalendarDay(*value)
	return &day, err
}

func (s *Server) CreateTransaction(ctx context.Context, r *pb.CreateTransactionRequest) (*pb.CreateTransactionResponse, error) {
	user, err := s.owner(ctx)
	if err != nil {
		return nil, err
	}
	day, err := CalendarDay(r.OccurredOn)
	if err != nil {
		return nil, err
	}
	kind, err := DomainKind(r.Kind)
	if err != nil {
		return nil, err
	}
	key, err := optionalID(r.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	saved, replayed, err := s.ledger.CreateTransaction(ctx, user, usecase.CreateInput{CategoryName: r.CategoryName, Kind: kind, Date: day, AmountMinor: r.AmountMinor, Description: r.Description, Key: key})
	if err != nil {
		return nil, err
	}
	message, err := TransactionMessage(saved.Transaction, saved.CategoryName)
	if err != nil {
		return nil, err
	}
	return &pb.CreateTransactionResponse{Transaction: message, Replayed: replayed}, nil
}

func (s *Server) ListTransactions(ctx context.Context, r *pb.ListTransactionsRequest) (*pb.ListTransactionsResponse, error) {
	user, err := s.owner(ctx)
	if err != nil {
		return nil, err
	}
	from, err := optionalDay(r.From)
	if err != nil {
		return nil, err
	}
	to, err := optionalDay(r.To)
	if err != nil {
		return nil, err
	}
	category, err := optionalID(r.CategoryId)
	if err != nil {
		return nil, err
	}
	if r.Limit != nil && *r.Limit == 0 {
		return nil, rpcfault.Named("VALIDATION_ERROR").Err()
	}
	items, next, err := s.ledger.ListTransactions(ctx, user, usecase.ListInput{From: from, To: to, CategoryID: category, Limit: int(r.GetLimit()), Cursor: r.Cursor})
	if err != nil {
		return nil, err
	}
	resp := &pb.ListTransactionsResponse{NextCursor: next}
	for _, item := range items {
		message, err := TransactionMessage(item.Transaction, item.CategoryName)
		if err != nil {
			return nil, err
		}
		resp.Items = append(resp.Items, message)
	}
	return resp, nil
}

func budgetMessage(b usecase.Budget) *pb.Budget {
	return &pb.Budget{Id: b.ID.String(), CategoryId: b.CategoryID.String(), CategoryName: b.CategoryName, Month: b.Month.Format("2006-01"), LimitMinor: b.LimitMinor, CreatedAt: timestamppb.New(b.CreatedAt.UTC()), UpdatedAt: timestamppb.New(b.UpdatedAt.UTC())}
}

func (s *Server) UpsertBudget(ctx context.Context, r *pb.UpsertBudgetRequest) (*pb.UpsertBudgetResponse, error) {
	user, err := s.owner(ctx)
	if err != nil {
		return nil, err
	}
	month, err := CalendarMonth(r.Month)
	if err != nil {
		return nil, err
	}
	saved, created, err := s.ledger.UpsertBudget(ctx, user, r.CategoryName, month, r.LimitMinor)
	if err != nil {
		return nil, err
	}
	return &pb.UpsertBudgetResponse{Budget: budgetMessage(saved), Created: created}, nil
}

func (s *Server) ListBudgets(ctx context.Context, r *pb.ListBudgetsRequest) (*pb.ListBudgetsResponse, error) {
	user, err := s.owner(ctx)
	if err != nil {
		return nil, err
	}
	month, err := CalendarMonth(r.Month)
	if err != nil {
		return nil, err
	}
	items, next, err := s.ledger.ListBudgets(ctx, user, month, r.PageToken)
	if err != nil {
		return nil, err
	}
	resp := &pb.ListBudgetsResponse{NextPageToken: next}
	for _, item := range items {
		resp.Items = append(resp.Items, budgetMessage(item))
	}
	return resp, nil
}
