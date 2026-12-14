package client

import (
	"context"
	"time"

	"google.golang.org/grpc"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
)

type ledgerClient struct {
	pb.LedgerServiceClient
	timeout time.Duration
}

// Preserve the single HTTP response and a single deadline across all pages.
// A caller explicitly supplying a token asks for just that RPC page.
func (c ledgerClient) ListBudgets(ctx context.Context, req *pb.ListBudgetsRequest, opts ...grpc.CallOption) (*pb.ListBudgetsResponse, error) {
	if req.PageToken != nil {
		return c.LedgerServiceClient.ListBudgets(ctx, req, opts...)
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	result := &pb.ListBudgetsResponse{}
	token := ""
	for {
		current := token
		page, err := c.LedgerServiceClient.ListBudgets(ctx, &pb.ListBudgetsRequest{Month: req.Month, PageToken: &current}, opts...)
		if err != nil {
			return nil, err
		}
		if page == nil {
			return nil, rpcfault.Named("INTERNAL_ERROR").Err()
		}
		result.Items = append(result.Items, page.Items...)
		if page.NextPageToken == nil {
			return result, nil
		}
		if len(page.Items) == 0 || page.GetNextPageToken() == "" || page.GetNextPageToken() == token {
			return nil, rpcfault.Named("INTERNAL_ERROR").Err()
		}
		token = page.GetNextPageToken()
	}
}
