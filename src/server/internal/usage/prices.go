package usage

import (
	_ "embed"
	"encoding/json"
	"errors"
	"math/big"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

//go:embed prices.json
var embeddedPrices []byte

// rate is a price in millionths of a United States dollar per million tokens. A nil rate means the
// provider charges no such category.
type rate *int64

// modelRates holds the four rates of one model.
type modelRates struct {
	input, cacheRead, cacheWrite, output rate
}

// PriceTable holds the server's versioned table of first-party standard token rates.
type PriceTable struct {
	Version string
	models  map[string]modelRates
}

var errPriceTable = errors.New("The usage price table is invalid.")

// prices is the table that the server ships. A broken table stops the program at its start.
var prices = mustParsePrices(embeddedPrices)

func mustParsePrices(data []byte) PriceTable {
	table, err := parsePrices(data)
	if err != nil {
		panic(err)
	}
	return table
}

func parsePrices(data []byte) (PriceTable, error) {
	var file struct {
		Version string                        `json:"version"`
		Models  map[string]map[string]*string `json:"models"`
	}
	if err := json.Unmarshal(data, &file); err != nil || file.Version == "" || len(file.Models) == 0 {
		return PriceTable{}, errPriceTable
	}
	table := PriceTable{Version: file.Version, models: make(map[string]modelRates, len(file.Models))}
	for model, fields := range file.Models {
		if len(fields) != 4 {
			return PriceTable{}, errPriceTable
		}
		var rates modelRates
		for name, target := range map[string]*rate{
			"input": &rates.input, "cache_read": &rates.cacheRead, "cache_write": &rates.cacheWrite, "output": &rates.output,
		} {
			text, present := fields[name]
			if !present {
				return PriceTable{}, errPriceTable
			}
			if text == nil {
				continue
			}
			micros, ok := parseMicros(*text)
			if !ok {
				return PriceTable{}, errPriceTable
			}
			*target = &micros
		}
		if rates.input == nil || rates.output == nil {
			return PriceTable{}, errPriceTable
		}
		table.models[model] = rates
	}
	return table, nil
}

// parseMicros reads a decimal number of dollars with at most six fractional digits as millionths.
func parseMicros(text string) (int64, bool) {
	whole, fraction, _ := strings.Cut(text, ".")
	if whole == "" || len(fraction) > 6 || strings.HasPrefix(whole, "-") || strings.HasPrefix(whole, "+") {
		return 0, false
	}
	units, err := strconv.ParseInt(whole, 10, 32)
	if err != nil {
		return 0, false
	}
	fraction += strings.Repeat("0", 6-len(fraction))
	micros, err := strconv.ParseInt(fraction, 10, 32)
	if err != nil || strings.ContainsAny(fraction, "+-") {
		return 0, false
	}
	return units*1_000_000 + micros, true
}

// priceRow is the priced form of one model row of a turn.
type priceRow struct {
	modelID                              string
	input, cacheRead, cacheWrite, output *uint64
	tokens                               uint64
	priced                               bool
	// costPico is the estimate in millionths of a millionth of a dollar. Nil when the row is not priced.
	costPico *big.Int
}

// price sums one reported row and prices it. A row is priced when its model is in the table and
// every category that the model is charged for is present. A category that the provider does not
// charge for adds its tokens at no cost.
func (t PriceTable) price(row *linkv1.TurnModelUsage) priceRow {
	result := priceRow{
		modelID: row.GetModelId(),
		input:   row.InputTokens, cacheRead: row.CacheReadTokens,
		cacheWrite: row.CacheWriteTokens, output: row.OutputTokens,
	}
	for _, count := range []*uint64{row.InputTokens, row.CacheReadTokens, row.CacheWriteTokens, row.OutputTokens} {
		if count != nil {
			result.tokens += *count
		}
	}
	rates, known := t.models[result.modelID]
	if row.ModelId == nil || !known {
		return result
	}
	cost := new(big.Int)
	for _, category := range []struct {
		count *uint64
		rate  rate
	}{
		{row.InputTokens, rates.input}, {row.CacheReadTokens, rates.cacheRead},
		{row.CacheWriteTokens, rates.cacheWrite}, {row.OutputTokens, rates.output},
	} {
		if category.rate == nil {
			continue
		}
		if category.count == nil {
			return result
		}
		term := new(big.Int).SetUint64(*category.count)
		cost.Add(cost, term.Mul(term, big.NewInt(*category.rate)))
	}
	result.priced, result.costPico = true, cost
	return result
}

// hasCounts reports whether the row carries at least one token count.
func (r priceRow) hasCounts() bool {
	return r.input != nil || r.cacheRead != nil || r.cacheWrite != nil || r.output != nil
}
