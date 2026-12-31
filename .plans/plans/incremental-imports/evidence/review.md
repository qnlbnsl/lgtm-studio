# Corrections after independent review

On 2026-12-30, separate Claude Opus 5.6 High sessions reviewed the runner, the refresh logic, the drawing pipeline and the independent browser checks.
The reviewers traced the code.
The builders ran the tests.

## A shared source can affect another route

An earlier comparison looked only at the declarations in each changed file.
It could miss a second changed module, an indirect cycle, a shared store or a layout rendered above a route.
The comparison now widens for those cases.
The runner checks both committed trees within fixed bounds.
A second edit to the same source also changes the saved setup identity.
Tests include directory entry points, wrappers, mutable exports, ordinary stylesheets and more than 64 independent sources.

## Verification belongs to every affected assignment

Two teams can cover the same component.
The release now checks the declared components and screens of each assignment across selected directories.
A lead declaration remains in scope unless its independent use is established and another assignment covers it.
A later drawing check cannot change the review declaration by itself.
The cursor advances only over evidence from the previous comparison.
A second interruption cannot overwrite a passing baseline with an unchecked drawing.

## A text edit must preserve the meaning of a click

The saved and live captures can encode identical characters differently.
The comparison normalizes those values for fonts, interaction state and destinations.
Links on repeated controls and placed instances use the surrounding labels during both a patch and a complete replacement.
The editor tests exercise wrapped rows, flat rows, distinct button labels and deferred links.

## Old success cannot conceal current failure

The browser records load failures and retains hard failures after unrelated registrations.
A blocked request can surface before the frame handler runs.
The tests cover a script refused by the page policy, a missing script and a temporary outage.
A rejection revokes the previous pass even when another team updates the record during the review.
Theme checks add dependencies to the ordinary observation.
A removed file invalidates only the observations that used it.
A changed shared script invalidates both states in the two-state test.

The [verification record](results.md) separates the measured savings from work that still needs a check.
