#!/bin/sh
# Prints the app's version, which is only written down in Cargo.toml.
sed -n 's/^version = "\(.*\)"/\1/p' "$(dirname "$0")/../Cargo.toml" | head -1
