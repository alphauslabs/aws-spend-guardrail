package activity

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// The trail access alert (fix-trail-access-alert): what AWS refused, read out
// of the SDK's error text, so the alert can say it in sentences.

// denial is one refused trail read.
type denial struct {
	Action   string // e.g. s3:GetObject, s3:ListBucket, kms:Decrypt
	Resource string // the bucket name or the KMS key ARN
	IsKey    bool   // the resource is a KMS key
	Role     string // the guard's role name
	Reason   string // reasonNoResource, reasonExplicit, reasonNoIdentity, or ""
	Files    int    // trail files refused in the run
	First    error  // the first access error
}

const (
	reasonNoResource = "no resource-based policy allows"
	reasonExplicit   = "an explicit deny"
	reasonNoIdentity = "no identity-based policy allows"
)

var (
	reAction   = regexp.MustCompile(`is not authorized to perform: (\S+)`)
	reResource = regexp.MustCompile(`on resource: \\?"?(arn:[^"\\\s]+)`)
	reRole     = regexp.MustCompile(`assumed-role/([^/\s]+)/`)
	reReason   = regexp.MustCompile(`because (` + reasonNoResource + `|` + reasonExplicit + `|` + reasonNoIdentity + `)`)
)

// isAccessError reports whether err, or any error joined in it, is an access
// error.
func isAccessError(err error) bool {
	for _, e := range leaves(err) {
		if accessText(e.Error()) {
			return true
		}
	}
	return false
}

func accessText(s string) bool {
	return strings.Contains(s, "AccessDenied") || strings.Contains(s, "KMS") && strings.Contains(s, "denied")
}

// leaves flattens joined errors into the errors joined.
func leaves(err error) []error {
	if err == nil {
		return nil
	}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var out []error
		for _, e := range j.Unwrap() {
			out = append(out, leaves(e)...)
		}
		return out
	}
	return []error{err}
}

// accessDenial reads the first access error in err, and counts the refused
// trail files (errors from reading one, which start with "read "). ok is
// false when err holds no access error.
func accessDenial(err error) (d denial, ok bool) {
	for _, e := range leaves(err) {
		s := e.Error()
		if !accessText(s) {
			continue
		}
		if strings.HasPrefix(s, "read ") {
			d.Files++
		}
		if d.First != nil {
			continue
		}
		d.First = e
		if m := reAction.FindStringSubmatch(s); m != nil {
			d.Action = m[1]
		}
		if m := reResource.FindStringSubmatch(s); m != nil {
			arn := m[1]
			if rest, found := strings.CutPrefix(arn, "arn:aws:s3:::"); found {
				d.Resource, _, _ = strings.Cut(rest, "/")
			} else if strings.Contains(arn, ":kms:") {
				d.Resource, d.IsKey = arn, true
			} else {
				d.Resource = arn
			}
		}
		if m := reRole.FindStringSubmatch(s); m != nil {
			d.Role = m[1]
		}
		if m := reReason.FindStringSubmatch(s); m != nil {
			d.Reason = m[1]
		}
		ok = true
	}
	return d, ok
}

// cause is the sentence saying what was refused, for the alert and the event.
func (d denial) cause() string {
	if d.Action == "" || d.Resource == "" {
		return "Access to the trail's files was denied."
	}
	service := "S3"
	if strings.HasPrefix(d.Action, "kms:") {
		service = "KMS"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s refused %s", service, d.Action)
	switch {
	case d.Files == 1:
		b.WriteString(" on 1 trail file")
	case d.Files > 1:
		fmt.Fprintf(&b, " on %d trail files", d.Files)
	}
	if d.IsKey {
		fmt.Fprintf(&b, " with KMS key %s", d.Resource)
	} else if d.Files > 0 {
		fmt.Fprintf(&b, " in bucket %s", d.Resource)
	} else {
		fmt.Fprintf(&b, " on bucket %s", d.Resource)
	}
	if d.Role != "" {
		fmt.Fprintf(&b, " to the guard's role %s", d.Role)
	}
	switch d.Reason {
	case reasonNoResource:
		if d.IsKey {
			b.WriteString(", because no key policy statement allows it")
		} else {
			b.WriteString(", because no bucket policy statement allows it")
		}
	case reasonExplicit:
		b.WriteString(", because a policy explicitly denies it")
	case reasonNoIdentity:
		b.WriteString(", because the guard's role isn't allowed it")
	}
	b.WriteString(".")
	return b.String()
}

// check is the sentence saying what to look at.
func (d denial) check() string {
	const docs = ` (see "Enabling it" in docs/ai-guard.md)`
	switch {
	case d.Reason == reasonExplicit:
		return "Check for a deny in a service control policy, the bucket or key policy, or a VPC endpoint policy" + docs + "."
	case d.Reason == reasonNoIdentity:
		return "Check that the stack's TrailBucket and TrailKmsKeyArn name this bucket and key" + docs + "."
	case d.IsKey:
		return "Check the key policy" + docs + "."
	case d.Reason == reasonNoResource:
		return "Check the bucket policy and that the bucket's Object Ownership is Bucket owner enforced" + docs + "."
	default:
		return "Check the bucket policy, the bucket's Object Ownership, and the key policy if the trail is encrypted" + docs + "."
	}
}

// errNoDenial is what an empty denial reports as its error.
var errNoDenial = errors.New("access denied")

func (d denial) firstErr() error {
	if d.First == nil {
		return errNoDenial
	}
	return d.First
}
