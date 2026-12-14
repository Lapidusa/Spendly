package transportgrpc

import (
	"bytes"
	"io"

	"google.golang.org/grpc"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/services/ledger/internal/usecase"
)

func (s *Server) ImportTransactions(stream grpc.ClientStreamingServer[pb.ImportTransactionsRequest, pb.ImportTransactionsResponse]) error {
	ctx := stream.Context()
	owner, err := s.owner(ctx)
	if err != nil {
		return err
	}
	first, err := stream.Recv()
	if err == io.EOF {
		return usecase.ErrCSVFormat
	}
	if err != nil {
		return err
	}
	meta := first.GetMetadata()
	if meta == nil || meta.GetSizeBytes() < 0 {
		return usecase.ErrCSVFormat
	}
	// The advertised size is never trusted for allocation or admission.
	var data bytes.Buffer
	for {
		msg, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		part, ok := msg.GetPart().(*pb.ImportTransactionsRequest_Chunk)
		if !ok || len(part.Chunk) == 0 {
			return usecase.ErrCSVFormat
		}
		if len(part.Chunk) > s.csv.MaxBytes()-data.Len() {
			return usecase.ErrCSVLimit
		}
		data.Write(part.Chunk)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	result, err := s.csv.Import(ctx, owner, data.Bytes())
	if err != nil {
		return err
	}
	out := &pb.ImportTransactionsResponse{Processed: result.Processed, Imported: result.Imported, Replayed: result.Replayed, Rejected: result.Rejected, ErrorsTruncated: result.Truncated}
	for _, row := range result.Errors {
		out.Errors = append(out.Errors, &pb.ImportRowError{Row: row.Row, Code: row.Code, Message: row.Message})
	}
	return stream.SendAndClose(out)
}

type chunkWriter struct {
	grpc.ServerStreamingServer[pb.ExportTransactionsResponse]
}

func (w chunkWriter) Write(p []byte) (int, error) {
	sent := 0
	for len(p) > 0 {
		n := min(len(p), 64<<10)
		if err := w.Send(&pb.ExportTransactionsResponse{Chunk: bytes.Clone(p[:n])}); err != nil {
			return sent, err
		}
		sent += n
		p = p[n:]
	}
	return sent, nil
}

func (s *Server) ExportTransactions(req *pb.ExportTransactionsRequest, stream grpc.ServerStreamingServer[pb.ExportTransactionsResponse]) error {
	owner, err := s.owner(stream.Context())
	if err != nil {
		return err
	}
	from, err := optionalDay(req.From)
	if err != nil {
		return err
	}
	to, err := optionalDay(req.To)
	if err != nil {
		return err
	}
	return s.csv.Export(stream.Context(), owner, from, to, chunkWriter{stream})
}
