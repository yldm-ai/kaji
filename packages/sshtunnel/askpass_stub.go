//go:build js || ios || android

package sshtunnel

// AnswerSSH needs the system ssh client, which only desktop builds run.
func AnswerSSH() bool { return false }
