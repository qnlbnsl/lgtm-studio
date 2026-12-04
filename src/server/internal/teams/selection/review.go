package selection

import webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"

// Offer is a harness that can start a reviewer now, with the vendor of the choice that it would
// start with. A harness is available when the machine's description offers one of its choices and
// its account's usage does not exclude that choice.
type Offer struct {
	Harness, Vendor string
}

// PickReview chooses the harness of a reviewer among the available harnesses, which come in the
// order of the registry's file (stage 1, part 3, sprint B). Under every rule, the first harness
// whose vendor differs from the vendor of the subject's holder is taken. When none differs, the
// workflow's rule decides: "other preferred" takes the first available harness, of the same
// vendor; "other required" finds none; and "any" takes the lead's harness, or the first available
// harness when the lead's is not available. An unspecified rule is "other preferred". same is true
// when the pick is of the subject holder's vendor. ok is false when no harness fits.
func PickReview(available []Offer, subjectVendor string, rule webv1.ReviewVendorRule, leadHarness string) (pick Offer, same, ok bool) {
	for _, offer := range available {
		if DifferentVendors(offer.Vendor, subjectVendor) {
			return offer, false, true
		}
	}
	if rule == webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_REQUIRED || len(available) == 0 {
		return Offer{}, false, false
	}
	if rule == webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_ANY {
		for _, offer := range available {
			if offer.Harness == leadHarness {
				return offer, SameVendor(offer.Vendor, subjectVendor), true
			}
		}
	}
	return available[0], SameVendor(available[0].Vendor, subjectVendor), true
}

// DifferentVendors reports whether both models have verified, distinct vendors.
func DifferentVendors(first, second string) bool {
	return first != "" && second != "" && first != second
}

// SameVendor reports whether both models have the same verified vendor.
func SameVendor(first, second string) bool {
	return first != "" && first == second
}
