package client

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcmeta"
)

// Use the same transport and interceptors as the Gateway client.
func (f *ledgerFixture) GetSummary(ctx context.Context, in *pb.GetSummaryRequest) (*pb.GetSummaryResponse, error) {
	f.observed <- observe(ctx)
	return &pb.GetSummaryResponse{From: in.From, To: in.To}, nil
}

func TestSummaryTransport(t *testing.T) {
	f := setup(t, time.Second)
	user, id := uuid.New(), uuid.NewString()
	ctx := rpcmeta.WithVerifiedUser(rpcmeta.WithRequestID(t.Context(), id), user)
	_, err := f.Ledger.GetSummary(ctx, &pb.GetSummaryRequest{From: "0001-01-01", To: "9999-12-31"})
	if err != nil {
		t.Fatal(err)
	}
	o := receive(t, f.ledger.observed)
	if o.id != id || o.user != user || o.private || o.deadline.IsZero() {
		t.Fatal("report metadata or deadline")
	}
}
