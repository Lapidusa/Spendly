package main

import (
	"github.com/Lapidusa/Spendly/internal/process"
	"github.com/Lapidusa/Spendly/services/gateway/internal/app"
)

func main() { process.Main(app.Run) }
