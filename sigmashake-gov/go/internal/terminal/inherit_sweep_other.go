//go:build !linux && !darwin

package terminal

func listOpenFDs() []int { return nil }

func sweepInheritedPtmx(_ []int, _ map[int]bool) int { return 0 }
