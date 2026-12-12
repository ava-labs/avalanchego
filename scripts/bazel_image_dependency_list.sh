#!/usr/bin/env bash

# Targets compiled in the Bazel image builder. Keep this list shared by local
# image dependency preparation and the broader CI dependency preparation.
bazel_image_dependency_targets() {
  printf '%s\n' '//main:avalanchego'
}
