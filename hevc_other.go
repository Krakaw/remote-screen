//go:build !darwin

package main

func hasHEVCEncoder() bool { return false }
