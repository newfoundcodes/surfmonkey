package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The longest that each thing a reader sends may be. A search that is longer than a sentence is a paste, and a paste is
// more likely to hold what the reader did not mean to share.
const (
	maxPage    = 200
	maxQuery   = 100
	minQuery   = 2
	maxComment = 500
)

var (
	// A path of the documentation: no query string and no fragment, which could hold anything.
	pageRE = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@%/-]*$`)
	// A language tag as the site writes them: en, es, pt-BR.
	langRE = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8})?$`)
	// An address of e-mail, as a pattern that is wide on purpose: a false alarm drops a search, a miss keeps an address.
	emailRE = regexp.MustCompile(`[^\s@]+@[^\s@]+\.[^\s@]+`)
	// Six digits in a row: a phone number, a card, an account, an id of a person.
	digitsRE = regexp.MustCompile(`[0-9]{6,}`)
)

// cleanPage is the path of a page of the documentation, or false when what was sent is not one.
func cleanPage(page string) (string, bool) {
	if len(page) > maxPage || !pageRE.MatchString(page) || strings.Contains(page, "..") || strings.Contains(page, "//") {
		return "", false
	}
	return page, true
}

// cleanLang is the language of a page; a page that does not say is English, which is what the site is written in.
func cleanLang(lang string) (string, bool) {
	if lang == "" {
		return "en", true
	}
	if !langRE.MatchString(lang) {
		return "", false
	}
	return lang, true
}

// cleanQuery is what a reader searched for, in the form that is stored: spaces collapsed, lower case. It is false when the
// text is too short or too long, has a control character in it, or looks like something that is not a search (see
// looksPrivate), and then nothing is stored.
func cleanQuery(query string) (string, bool) {
	query = strings.ToLower(strings.Join(strings.Fields(query), " "))
	n := utf8.RuneCountInString(query)
	if n < minQuery || n > maxQuery || hasControl(query) || looksPrivate(query) {
		return "", false
	}
	return query, true
}

// cleanComment is what a reader wrote when the page did not help, or false when it is too long or has a control character in it
// that a line break is not. An empty comment is fine, and so is one that is only spaces, which becomes an empty one. Whether it
// looks private is for the caller, which keeps the vote and drops the comment.
func cleanComment(comment string) (text string, ok bool) {
	comment = strings.TrimSpace(comment)
	if utf8.RuneCountInString(comment) > maxComment {
		return "", false
	}
	// A line break is fine in a comment; the other controls are not.
	for _, r := range comment {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return "", false
		}
	}
	return comment, true
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// looksPrivate is whether text has in it what a reader is not meant to be sending to a collector of statistics: an address of
// e-mail, a long number, or a long run of letters and digits that is a key or a token. The documentation tells how to use API keys,
// and a reader who pastes a real one into the search box is the case that this is for. The rules are crude and wide on purpose.
func looksPrivate(text string) bool {
	if emailRE.MatchString(text) || digitsRE.MatchString(text) {
		return true
	}
	for _, word := range strings.Fields(text) {
		if len(word) >= 20 && strings.ContainsFunc(word, unicode.IsDigit) && strings.ContainsFunc(word, unicode.IsLetter) {
			return true
		}
	}
	return false
}
