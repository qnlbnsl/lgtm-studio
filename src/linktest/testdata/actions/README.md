The action files of the paired checks F1 to F5 of sprint F of the rest of the website.

The fixture copies this folder into its repository and commits it.
A step of `check.yml` waits while the file `actions-hold` exists in the run's home folder, so that a check can watch a step that runs.
`full.yml` fails with a failing JUnit report when the commit holds a file named `broken`.
