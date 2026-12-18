package imap

import (
	"regexp"
	"sort"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// IMAP flags are JMAP keywords (RFC 8621 §4.1.1): \Seen is $seen and so
// on, and \Deleted, which JMAP has no use for, is kept as $deleted until
// the message is expunged. Other keywords pass through in lower case, as
// Mailsail stores them, so a label is an IMAP keyword too. Thunderbird's
// Junk and NonJunk are the standard $junk and $notjunk.
var systemFlags = map[imap.Flag]string{
	imap.FlagSeen:     "$seen",
	imap.FlagAnswered: "$answered",
	imap.FlagFlagged:  "$flagged",
	imap.FlagDraft:    "$draft",
	imap.FlagDeleted:  "$deleted",
}

var keywordFlags = map[string]imap.Flag{
	"$seen":      imap.FlagSeen,
	"$answered":  imap.FlagAnswered,
	"$flagged":   imap.FlagFlagged,
	"$draft":     imap.FlagDraft,
	"$deleted":   imap.FlagDeleted,
	"$forwarded": imap.FlagForwarded,
	"$junk":      imap.FlagJunk,
	"$notjunk":   imap.FlagNotJunk,
	"$phishing":  imap.FlagPhishing,
	"$mdnsent":   imap.FlagMDNSent,
}

var aliases = map[string]string{"junk": "$junk", "nonjunk": "$notjunk", "notjunk": "$notjunk"}

// protectedKeywords belong to Mailsail's own features: IMAP clients see
// them but cannot set or clear them.
var protectedKeywords = map[string]bool{"$snoozed": true}

var keywordRe = regexp.MustCompile(`^[\x21-\x7e]{1,255}$`)

// keyword returns the keyword for a flag, or "" for one that is not kept
// (\Recent, unknown system flags, names JMAP does not allow).
func keyword(f imap.Flag) string {
	for sf, k := range systemFlags {
		if strings.EqualFold(string(f), string(sf)) {
			return k
		}
	}
	k := strings.ToLower(string(f))
	if strings.HasPrefix(k, `\`) || !keywordRe.MatchString(k) || strings.ContainsAny(k, `()]{%*"\`) {
		return ""
	}
	if a, ok := aliases[k]; ok {
		k = a
	}
	if protectedKeywords[k] {
		return ""
	}
	return k
}

// flags returns the IMAP flags of a message's keywords.
func flags(keywords []string) []imap.Flag {
	out := make([]imap.Flag, 0, len(keywords))
	for _, k := range keywords {
		if f, ok := keywordFlags[k]; ok {
			out = append(out, f)
		} else {
			out = append(out, imap.Flag(k))
		}
	}
	return out
}

// applyStore works out a message's keywords after a STORE: what to set
// and what to clear.
func applyStore(current []string, op imap.StoreFlagsOp, list []imap.Flag) (add, remove []string) {
	have := map[string]bool{}
	for _, k := range current {
		have[k] = true
	}
	named := map[string]bool{}
	for _, f := range list {
		if k := keyword(f); k != "" {
			named[k] = true
		}
	}
	switch op {
	case imap.StoreFlagsAdd:
		for k := range named {
			if !have[k] {
				add = append(add, k)
			}
		}
	case imap.StoreFlagsDel:
		for k := range named {
			if have[k] {
				remove = append(remove, k)
			}
		}
	case imap.StoreFlagsSet:
		for k := range named {
			if !have[k] {
				add = append(add, k)
			}
		}
		for k := range have {
			if !named[k] && !protectedKeywords[k] {
				remove = append(remove, k)
			}
		}
	}
	sort.Strings(add)
	sort.Strings(remove)
	return add, remove
}

// keywordsOf returns the keywords to file an appended message with.
func keywordsOf(list []imap.Flag) map[string]bool {
	out := map[string]bool{}
	for _, f := range list {
		if k := keyword(f); k != "" {
			out[k] = true
		}
	}
	return out
}

// selectFlags are the flags announced when a mailbox is selected.
var selectFlags = []imap.Flag{
	imap.FlagSeen, imap.FlagAnswered, imap.FlagFlagged, imap.FlagDeleted, imap.FlagDraft,
	imap.FlagForwarded, imap.FlagJunk, imap.FlagNotJunk,
}
