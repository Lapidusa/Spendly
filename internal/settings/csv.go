package settings

import (
	"fmt"
	"strconv"
)

const DefaultCSVBytes = 5 << 20

func csvLimit(key string, fallback, max int) (int, error) {
	n, err := strconv.Atoi(String(key, strconv.Itoa(fallback)))
	if err != nil || n < 1 || n > max {
		return 0, fmt.Errorf("%s must be between 1 and %d", key, max)
	}
	return n, nil
}

func CSVBytes() (int, error) { return csvLimit("CSV_MAX_FILE_SIZE", DefaultCSVBytes, 16<<20) }

type CSV struct{ Bytes, Rows, Workers int }

func LoadCSV() (CSV, error) {
	var c CSV
	var err error
	if c.Bytes, err = CSVBytes(); err != nil {
		return CSV{}, err
	}
	if c.Rows, err = csvLimit("CSV_MAX_ROWS", 10000, 100000); err != nil {
		return CSV{}, err
	}
	if c.Workers, err = csvLimit("CSV_WORKERS", 4, 32); err != nil {
		return CSV{}, err
	}
	return c, nil
}
