#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
output="$(mktemp -d /tmp/originos-program-tests.XXXXXX)"
# Keep temporary outputs for inspecting a failure; never touch shared build/.
for name in shell tools huginn memory; do
    cc -std=c11 -Wall -Wextra -Werror -g -fsanitize=address,undefined \
        -fno-omit-frame-pointer "programs/tests/${name}_test.c" -o "$output/$name-test"
    "$output/$name-test"
done
echo "Host test artifacts: $output"
