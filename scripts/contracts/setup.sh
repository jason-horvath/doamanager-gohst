#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
python3 -m venv .local/contract-tools
.local/contract-tools/bin/python -m pip install -r scripts/contracts/requirements.txt
