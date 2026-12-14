package transportgrpc

import (
	"context"

	_ "google.golang.org/grpc/encoding/gzip" // Accept gzip negotiated for GetSummary.
	"google.golang.org/protobuf/proto"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/pkg/grpcutil"
	"github.com/Lapidusa/Spendly/services/ledger/internal/domain"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

func usageMessage(b *domain.BudgetUsage) *pb.BudgetUsage {
	if b == nil {
		return nil
	}
	return &pb.BudgetUsage{BudgetMinor: b.Limit, RemainingMinor: b.Remaining, BudgetUsageBasisPoints: b.UsageBasisPoints}
}

func monthMessages(months []usecase.MonthSummary) []*pb.MonthSummary {
	out := make([]*pb.MonthSummary, 0, len(months))
	for _, m := range months {
		out = append(out, &pb.MonthSummary{
			Month: m.Month.Format("2006-01"), IncomeMinor: m.Income, SpentMinor: m.Spent,
			BalanceMinor: m.Balance, Budget: usageMessage(m.Budget),
		})
	}
	return out
}

func (s *Server) GetSummary(ctx context.Context, in *pb.GetSummaryRequest) (*pb.GetSummaryResponse, error) {
	user, err := s.owner(ctx)
	if err != nil {
		return nil, err
	}
	from, err := domain.ReportDate(in.GetFrom())
	if err != nil {
		return nil, err
	}
	to, err := domain.ReportDate(in.GetTo())
	if err != nil {
		return nil, err
	}
	summary, err := s.reports.GetSummary(ctx, user, from, to)
	if err != nil {
		return nil, err
	}
	out := &pb.GetSummaryResponse{
		From: in.From, To: in.To, IncomeMinor: summary.Income, ExpenseMinor: summary.Spent,
		BalanceMinor: summary.Balance, Budget: usageMessage(summary.Budget),
		Months: monthMessages(summary.Months),
	}
	for _, c := range summary.Categories {
		out.Categories = append(out.Categories, &pb.CategorySummary{
			CategoryId: c.ID.String(), CategoryName: c.Name, IncomeMinor: c.Income, SpentMinor: c.Spent,
			ExpenseShareBasisPoints: c.ExpenseShareBasisPoints,
			Budget:                  usageMessage(c.Budget), Months: monthMessages(c.Months),
		})
	}
	if proto.Size(out) > grpcutil.MaxSummaryBytes {
		return nil, rpcfault.Named("OVERLOADED").Err()
	}
	return out, nil
}
