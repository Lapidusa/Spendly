package handler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"google.golang.org/grpc"

	pb "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"github.com/Lapidusa/Spendly/internal/rpcfault"
	"github.com/Lapidusa/Spendly/services/gateway/internal/response"
)

type CSV struct {
	Finance
	MaxBytes int
	Timeout  time.Duration
}

type csvError struct {
	Row     int32  `json:"row"`
	Code    string `json:"code"`
	Message string `json:"message"`
}
type csvResult struct {
	Processed int32      `json:"processed"`
	Imported  int32      `json:"imported"`
	Replayed  int32      `json:"replayed"`
	Rejected  int32      `json:"rejected"`
	Errors    []csvError `json:"errors"`
	Truncated bool       `json:"errors_truncated"`
}

// Only the streaming handlers extend HTTP deadlines. Allow time to return
// an ordinary JSON error when the stream deadline expires before HTTP 200.
func (c CSV) streamContext(w http.ResponseWriter, r *http.Request) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(r.Context(), c.Timeout)
	deadline, _ := ctx.Deadline()
	ctrl := http.NewResponseController(w)
	if r.Method == http.MethodPost {
		_ = ctrl.SetReadDeadline(deadline)
	}
	_ = ctrl.SetWriteDeadline(deadline.Add(5 * time.Second))
	return ctx, cancel
}

func (c CSV) Import(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" || len(r.Header.Values("Idempotency-Key")) != 0 {
		invalid(c.Log, w, r)
		return
	}
	typ, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || len(r.Header.Values("Content-Type")) != 1 || typ != "text/csv" ||
		(len(params) != 0 && (len(params) != 1 || !strings.EqualFold(params["charset"], "utf-8"))) || len(r.Header.Values("Content-Encoding")) != 0 {
		response.Error(c.Log, w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Ожидается text/csv в UTF-8")
		return
	}
	if r.ContentLength > int64(c.MaxBytes) {
		response.GRPC(c.Log, w, r, rpcfault.Named("FILE_TOO_LARGE").Err())
		return
	}
	ctx, cancel := c.streamContext(w, r)
	defer cancel()
	stream, err := c.Client.ImportTransactions(ctx)
	if err != nil {
		response.GRPC(c.Log, w, r, err)
		return
	}
	body := http.MaxBytesReader(w, r.Body, int64(c.MaxBytes))
	result, err := upload(ctx, stream, body, r.ContentLength)
	if err != nil {
		cancel()
		response.GRPC(c.Log, w, r, err)
		return
	}
	if result == nil || result.Processed != result.Imported+result.Replayed+result.Rejected {
		response.GRPC(c.Log, w, r, rpcfault.Named("INTERNAL_ERROR").Err())
		return
	}
	out := csvResult{result.Processed, result.Imported, result.Replayed, result.Rejected, make([]csvError, 0, len(result.Errors)), result.ErrorsTruncated}
	for _, item := range result.Errors {
		out.Errors = append(out.Errors, csvError{item.Row, item.Code, item.Message})
	}
	response.JSON(c.Log, w, http.StatusOK, out)
}

func upload(ctx context.Context, stream grpc.ClientStreamingClient[pb.ImportTransactionsRequest, pb.ImportTransactionsResponse], body io.Reader, length int64) (*pb.ImportTransactionsResponse, error) {
	meta := &pb.ImportMetadata{}
	if length >= 0 {
		meta.SizeBytes = &length
	}
	send := func(msg *pb.ImportTransactionsRequest) error {
		err := stream.Send(msg)
		if err == io.EOF {
			// Send may only signal stream termination. Recover the actual status.
			_, err = stream.CloseAndRecv()
			if err == nil {
				return rpcfault.Named("INTERNAL_ERROR").Err()
			}
		}
		return err
	}
	if err := send(&pb.ImportTransactionsRequest{Part: &pb.ImportTransactionsRequest_Metadata{Metadata: meta}}); err != nil {
		return nil, err
	}
	buf := make([]byte, 64<<10)
	var count int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, readErr := body.Read(buf)
		if readErr != nil && readErr != io.EOF {
			var max *http.MaxBytesError
			var timeout net.Error
			switch {
			case errors.As(readErr, &max):
				return nil, rpcfault.Named("FILE_TOO_LARGE").Err()
			case errors.As(readErr, &timeout) && timeout.Timeout():
				return nil, context.DeadlineExceeded
			default:
				return nil, rpcfault.Named("VALIDATION_ERROR").Err()
			}
		}
		if n > 0 {
			count += int64(n)
			if err := send(&pb.ImportTransactionsRequest{Part: &pb.ImportTransactionsRequest_Chunk{Chunk: bytes.Clone(buf[:n])}}); err != nil {
				return nil, err
			}
		}
		if readErr == io.EOF {
			if length >= 0 && length != count {
				return nil, rpcfault.Named("VALIDATION_ERROR").Err()
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return stream.CloseAndRecv()
		}
	}
}

func (c CSV) Export(w http.ResponseWriter, r *http.Request) {
	q, ok := transactionQuery(r)
	if !ok || q.Limit != nil || q.Cursor != nil || q.CategoryId != nil {
		invalid(c.Log, w, r)
		return
	}
	ctx, cancel := c.streamContext(w, r)
	defer cancel()
	stream, err := c.Client.ExportTransactions(ctx, &pb.ExportTransactionsRequest{From: q.From, To: q.To})
	if err != nil {
		response.GRPC(c.Log, w, r, err)
		return
	}
	started := false
	ctrl := http.NewResponseController(w)
	for {
		msg, err := stream.Recv()
		if err == io.EOF && started {
			return
		}
		if err != nil || len(msg.GetChunk()) == 0 {
			if started {
				panic(http.ErrAbortHandler)
			}
			if err == nil || err == io.EOF {
				err = rpcfault.Named("INTERNAL_ERROR").Err()
			}
			response.GRPC(c.Log, w, r, err)
			return
		}
		if !started {
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="transactions.csv"`)
			w.Header().Set("Cache-Control", "no-store")
			started = true
		}
		if n, err := w.Write(msg.Chunk); err != nil || n != len(msg.Chunk) {
			panic(http.ErrAbortHandler)
		}
		if err := ctrl.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			panic(http.ErrAbortHandler)
		}
	}
}
