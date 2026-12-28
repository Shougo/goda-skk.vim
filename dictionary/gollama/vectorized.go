//go:build !amd64 || amd64.v2

package gollama

// vectorized reports whether go-llama uses the vector instructions.
const vectorized = true
