package client

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
)

type budgetPages struct {
	pb.LedgerServiceClient
	calls       int
	deadline    time.Time
	secondToken *string
	err         error
}

func (p *budgetPages) ListBudgets(ctx context.Context, in *pb.ListBudgetsRequest, _ ...grpc.CallOption) (*pb.ListBudgetsResponse, error) {
	d, ok := ctx.Deadline()
	p.calls++
	if !ok || in.Month != "2026-12" || in.PageToken == nil {
		return nil, rpcfault.Named("VALIDATION_ERROR").Err()
	}
	if p.calls == 1 && *in.PageToken == "" {
		p.deadline = d
		return &pb.ListBudgetsResponse{Items: []*pb.Budget{{Id: "one"}}, NextPageToken: proto.String("next")}, nil
	}
	if p.calls != 2 || *in.PageToken != "next" || !d.Equal(p.deadline) {
		return nil, rpcfault.Named("VALIDATION_ERROR").Err()
	}
	return &pb.ListBudgetsResponse{Items: []*pb.Budget{{Id: "two"}}, NextPageToken: p.secondToken}, p.err
}

func TestBudgetPagesShareDeadline(t *testing.T) {
	for _, tc := range []struct {
		second *string
		err    error
		want   codes.Code
	}{
		{nil, nil, codes.OK}, {proto.String("next"), nil, codes.Internal}, {nil, rpcfault.Named("CONFLICT").Err(), codes.Aborted},
	} {
		p := &budgetPages{secondToken: tc.second, err: tc.err}
		client := ledgerClient{p, time.Second}
		req := &pb.ListBudgetsRequest{Month: "2026-12"}
		got, err := client.ListBudgets(t.Context(), req)
		if req.PageToken != nil || status.Code(err) != tc.want || p.calls != 2 {
			t.Fatal("unexpected pagination result")
		}
		if err != nil && got != nil {
			t.Fatal("partial result returned")
		}
		if err == nil && (len(got.Items) != 2 || got.Items[1].Id != "two" || got.NextPageToken != nil) {
			t.Fatal("incorrect combined budget list")
		}
	}
}
