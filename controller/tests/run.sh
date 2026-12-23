#!/bin/sh
# Run each controller test in its own process. Needs paho-mqtt only for main.py, not for these.
cd "$(dirname "$0")" || exit 1
PY=${PYTHON:-python3}
for t in test_control.py test_replay.py test_model.py; do
    PYTHONPATH=../app "$PY" "$t" || exit 1
done
