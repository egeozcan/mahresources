---
outputShape: Resource object with ID (uint), Name (string), Hash (string), currentVersionId (uint)
exitCodes: 0 on success; 1 on any error
relatedCmds: resource versions, resource version, resource version-restore
---

# Long

Create a new Resource from one version of an existing Resource. The new
Resource has a single version holding that version's file; the file is
shared on disk, not copied. It copies the source's name, description,
meta, categories, owner, tags, groups and notes, but not its Series. The
source Resource and its versions are not changed. Any stored version
can be forked, the current one included. Both `--resource-id` and
`--version-id` are required, and the version must belong to that
Resource.

# Example

  # Fork version 17 of resource 42 into a new resource
  mr resource version-fork --resource-id 42 --version-id 17

  # Print the new resource as JSON
  mr resource version-fork --resource-id 42 --version-id 17 --json

  # mr-doctest: upload, fork the current version, assert a new resource with one version
  GRP=$(mr group create --name "doctest-vfork-$$-$RANDOM" --json | jq -r '.ID')
  ID=$(mr resource upload ./testdata/sample.jpg --owner-id=$GRP --name "fork-test-$$" --json | jq -r '.[0].ID')
  V=$(mr resource versions $ID --json | jq -r '.[0].id')
  FORK=$(mr resource version-fork --resource-id $ID --version-id $V --json | jq -r '.ID')
  test "$FORK" != "$ID"
  test "$(mr resource versions $FORK --json | jq -r 'length')" -eq 1
