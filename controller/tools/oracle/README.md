# Python oracle

`control.py`, `forecast.py`, `usage.py` and `learning.py` are the Python reference controller,
the one the Go port in `internal/control` was translated from. They're kept only to regenerate the golden runs:

```sh
python3 -I tools/oracle/gen_golden.py   # writes testdata/golden/*.json.gz
```

`internal/control/golden_test.go` replays every recorded run and requires the Go controller
to make identical IR sends, log lines, statuses and status views.
