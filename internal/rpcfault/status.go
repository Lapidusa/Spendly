// Package rpcfault defines the public vocabulary at the RPC trust boundary.
package rpcfault

import (
	"context"
	"errors"
	ledgerv1 "github.com/Lapidusa/Spendly/gen/go/ledger/v1"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const Domain = "spendly"

type Definition struct {
	Code    codes.Code
	HTTP    int
	Message string
}

var catalog = map[string]Definition{
	"INVALID_ARGUMENT":        {codes.InvalidArgument, 400, "Некорректный запрос"},
	"VALIDATION_ERROR":        {codes.InvalidArgument, 400, "Ошибка проверки полей"},
	"INVALID_CREDENTIALS":     {codes.Unauthenticated, 401, "Неверная почта или пароль"},
	"LIMIT_BELOW_SPENT":       {codes.FailedPrecondition, 409, "Лимит ниже суммы расходов"},
	"UNAUTHENTICATED":         {codes.Unauthenticated, 401, "Требуется авторизация"},
	"PERMISSION_DENIED":       {codes.PermissionDenied, 403, "Доступ запрещён"},
	"NOT_FOUND":               {codes.NotFound, 404, "Объект не найден"},
	"USER_NOT_FOUND":          {codes.NotFound, 404, "Пользователь не найден"},
	"CATEGORY_NOT_FOUND":      {codes.NotFound, 404, "Категория не найдена"},
	"TRANSACTION_NOT_FOUND":   {codes.NotFound, 404, "Операция не найдена"},
	"BUDGET_NOT_FOUND":        {codes.NotFound, 404, "Бюджет не найден"},
	"ALREADY_EXISTS":          {codes.AlreadyExists, 409, "Объект уже существует"},
	"EMAIL_ALREADY_EXISTS":    {codes.AlreadyExists, 409, "Адрес почты уже зарегистрирован"},
	"CATEGORY_ALREADY_EXISTS": {codes.AlreadyExists, 409, "Категория уже существует"},
	"FAILED_PRECONDITION":     {codes.FailedPrecondition, 409, "Операция недоступна в текущем состоянии"},
	"BUDGET_EXCEEDED":         {codes.FailedPrecondition, 409, "Превышен лимит бюджета"},
	"IDEMPOTENCY_CONFLICT":    {codes.AlreadyExists, 409, "Ключ идемпотентности уже использован"},
	"CONFLICT":                {codes.Aborted, 409, "Конфликт операций"},
	"OUT_OF_RANGE":            {codes.OutOfRange, 400, "Значение вне допустимого диапазона"},
	"RATE_LIMITED":            {codes.ResourceExhausted, 429, "Слишком много запросов"},
	"FILE_TOO_LARGE":          {codes.ResourceExhausted, 413, "Файл слишком большой"},
	"OVERLOADED":              {codes.ResourceExhausted, 503, "Сервис перегружен"},
	"NOT_IMPLEMENTED":         {codes.Unimplemented, 501, "Метод ещё не реализован"},
	"SERVICE_UNAVAILABLE":     {codes.Unavailable, 503, "Сервис временно недоступен"},
	"DEADLINE_EXCEEDED":       {codes.DeadlineExceeded, 504, "Истекло время ожидания"},
	"CANCELED":                {codes.Canceled, 503, "Запрос отменён"},
	"INTERNAL_ERROR":          {codes.Internal, 500, "Внутренняя ошибка сервера"},
}

var defaults = map[codes.Code]string{
	codes.InvalidArgument: "INVALID_ARGUMENT", codes.Unauthenticated: "UNAUTHENTICATED", codes.PermissionDenied: "PERMISSION_DENIED",
	codes.NotFound: "NOT_FOUND", codes.AlreadyExists: "ALREADY_EXISTS", codes.Aborted: "CONFLICT", codes.FailedPrecondition: "FAILED_PRECONDITION",
	codes.OutOfRange: "OUT_OF_RANGE", codes.ResourceExhausted: "OVERLOADED", codes.Unimplemented: "NOT_IMPLEMENTED", codes.Unavailable: "SERVICE_UNAVAILABLE",
	codes.DeadlineExceeded: "DEADLINE_EXCEEDED", codes.Canceled: "CANCELED",
}

type Fault struct {
	Definition
	Reason string
	Fields []string
	Budget *ledgerv1.BudgetExceededDetail
}

func Named(reason string) Fault {
	d, ok := catalog[reason]
	if !ok {
		return Named("INTERNAL_ERROR")
	}
	return Fault{Definition: d, Reason: reason}
}

func validField(field string) bool {
	switch field {
	case "email", "password", "category_id", "category_name", "kind", "amount_minor", "description", "occurred_on", "idempotency_key", "month", "limit_minor", "from", "to", "cursor", "limit":
		return true
	}
	return false
}

func (f Fault) Err() error {
	st := status.New(f.Code, f.Message)
	st, _ = st.WithDetails(&errdetails.ErrorInfo{Domain: Domain, Reason: f.Reason})
	if f.Reason == "VALIDATION_ERROR" {
		detail := &errdetails.BadRequest{}
		for _, field := range f.Fields {
			if validField(field) {
				detail.FieldViolations = append(detail.FieldViolations, &errdetails.BadRequest_FieldViolation{Field: field, Description: "Некорректное значение"})
			}
		}
		if len(detail.FieldViolations) > 0 {
			st, _ = st.WithDetails(detail)
		}
	}
	if f.Reason == "BUDGET_EXCEEDED" && f.Budget != nil {
		st, _ = st.WithDetails(f.Budget)
	}
	return st.Err()
}

func From(err error) Fault {
	if errors.Is(err, context.Canceled) {
		return Named("CANCELED")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return Named("DEADLINE_EXCEEDED")
	}
	var carrier interface{ GRPCStatus() *status.Status }
	if !errors.As(err, &carrier) || carrier.GRPCStatus() == nil {
		return Named("INTERNAL_ERROR")
	}
	st := carrier.GRPCStatus()
	f := Named(defaults[st.Code()])
	if st.Code() == codes.Unknown || st.Code() == codes.DataLoss {
		f.Code = st.Code()
	}
	details := st.Details()
	for _, d := range details {
		info, ok := d.(*errdetails.ErrorInfo)
		if ok && info.Domain == Domain {
			if def, ok := catalog[info.Reason]; ok && def.Code == st.Code() {
				f = Named(info.Reason)
				break
			}
		}
	}
	for _, d := range details {
		switch v := d.(type) {
		case *errdetails.BadRequest:
			if f.Reason == "VALIDATION_ERROR" {
				for _, violation := range v.FieldViolations {
					if validField(violation.GetField()) && len(f.Fields) < 32 {
						f.Fields = append(f.Fields, violation.Field)
					}
				}
			}
		case *ledgerv1.BudgetExceededDetail:
			if f.Reason == "BUDGET_EXCEEDED" {
				f.Budget = &ledgerv1.BudgetExceededDetail{LimitMinor: v.LimitMinor, SpentMinor: v.SpentMinor, RemainingMinor: v.RemainingMinor, RequestedMinor: v.RequestedMinor}
			}
		}
	}
	return f
}
