package buildkitexec

import "testing"

func TestCheckPipIndexArg(t *testing.T) {
	for _, scenario := range []struct {
		name, dockerfile string
		valid            bool
	}{
		{"declared", "FROM python:3.12\nARG PIP_INDEX_URL\nRUN pip install -r requirements.txt\n", true},
		{"undeclared", "FROM python:3.12\nRUN python -m pip install -r requirements.txt\n", false},
		{"stage scope", "ARG PIP_INDEX_URL\nFROM python:3.12\nRUN pip3 install package\n", false},
		{"multi stage", "FROM python:3.12\nARG PIP_INDEX_URL\nRUN pip install a\nFROM python:3.12\nARG PIP_INDEX_URL\nRUN pip install b\n", true},
		{"continued", "FROM python:3.12\nRUN python -m \\\n  pip install package\n", false},
		{"no pip", "FROM alpine\nRUN echo ready\n", true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			if err := checkPipIndexArg(scenario.dockerfile); (err == nil) != scenario.valid {
				t.Fatalf("checkPipIndexArg() error = %v, valid=%v", err, scenario.valid)
			}
		})
	}
}
