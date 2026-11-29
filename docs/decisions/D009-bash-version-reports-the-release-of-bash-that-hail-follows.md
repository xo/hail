# D9. BASH_VERSION reports the release of bash that hail follows

Status: Decided.

The maintainer decided on 2026-11-28 that hail reports the version of bash
that it is compatible with, in the same form that bash reports it.
`$BASH_VERSION` and `$BASH_VERSINFO` hold the values that that release of bash
holds. D11 names the release.

`$HAIL_VERSION` holds the version of hail. A script that must behave
differently under hail tests `$HAIL_VERSION`. A script that tests
`$BASH_VERSION` gets the features of that release of bash.

`$BASH` holds the path of the hail binary, as bash holds its own path.

The models did not agree. Gemini and DeepSeek proposed a bash version, and
Astra proposed to leave the variables unset. [DESIGN.md](../DESIGN.md) holds
their answers.
