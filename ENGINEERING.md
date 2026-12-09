# Engineering walkthrough

## Reproduce the comparison

Use the [README setup](README.md) to start the bundled demo and run the checks.

Run the demo cold, repeat it warm, edit an input, and corrupt an already materialized output. Observe both the task graph and the output bytes.

## Verify the result

The edit invalidates the affected dependency path. Repairing the corrupted artifact restores its expected bytes and reuses downstream results whose keys still match.

## Explain the tradeoff

Reuse relies on deterministic tasks and declared inputs. A build that reads undeclared environment variables or remote state needs those values in its cache key or a sandbox to exclude them.
