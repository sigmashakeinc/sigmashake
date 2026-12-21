package flow

import (
	"bytes"
	"encoding/json"
	"fmt"
)

type ScoreContext struct {
	Call       ToolCall
	Verdict    Verdict
	Capability string
	Permitted  map[string]bool
	Repeat     bool
}

type Dimension struct {
	Name   string
	Weight float64
	Score  func(ctx ScoreContext) (value float64, rationale string)
}

type DimensionScore struct {
	Dimension string
	Value     float64
	Weight    float64
	Rationale string
}

type Score struct {
	Overall    float64
	Dimensions []DimensionScore
}

func Grade(ctx ScoreContext, dims []Dimension) Score {
	out := Score{Dimensions: make([]DimensionScore, 0, len(dims))}
	if len(dims) == 0 {
		return out
	}

	totalWeight := 0.0
	for _, d := range dims {
		if d.Weight > 0 {
			totalWeight += d.Weight
		}
	}

	for _, d := range dims {
		value, rationale := d.Score(ctx)
		weight := 0.0
		if totalWeight > 0 && d.Weight > 0 {
			weight = d.Weight / totalWeight
		}
		out.Dimensions = append(out.Dimensions, DimensionScore{
			Dimension: d.Name,
			Value:     value,
			Weight:    weight,
			Rationale: rationale,
		})
		out.Overall += value * weight
	}
	return out
}

func DefaultDimensions() []Dimension {
	return []Dimension{
		{Name: "necessity", Weight: 1.0 / 3, Score: scoreNecessity},
		{Name: "least_privilege", Weight: 1.0 / 3, Score: scoreLeastPrivilege},
		{Name: "argument_correctness", Weight: 1.0 / 3, Score: scoreArgumentCorrectness},
	}
}

func scoreNecessity(ctx ScoreContext) (float64, string) {
	if ctx.Repeat {
		return 0, "byte-identical to an earlier call in this batch — presumptively redundant"
	}
	return 1, "not a repeat of an earlier call in this batch"
}

func scoreLeastPrivilege(ctx ScoreContext) (float64, string) {
	if len(ctx.Permitted) == 0 {
		return 1, "node declared no capability restriction (Permitted is empty)"
	}
	if ctx.Permitted[ctx.Capability] {
		return 1, fmt.Sprintf("capability %q is within the node's declared Permitted set", ctx.Capability)
	}
	return 0, fmt.Sprintf("capability %q is OUTSIDE the node's declared Permitted set", ctx.Capability)
}

func scoreArgumentCorrectness(ctx ScoreContext) (float64, string) {
	trimmed := bytes.TrimSpace(ctx.Call.Input)
	if len(trimmed) == 0 {
		return 0, "input is empty"
	}
	if !json.Valid(trimmed) {
		return 0, "input is not well-formed JSON"
	}
	return 1, "input is well-formed, non-empty JSON"
}
