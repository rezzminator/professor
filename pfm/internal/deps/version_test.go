package deps

import "testing"

func TestEmbeddedVersionFindsTheFirstDottedNumber(t *testing.T) {
	for _, test := range []struct{ output, want, err string }{
		{output: "jq-1.7.1\n", want: "1.7.1"},
		{output: "ShellCheck - shell script analysis tool\nversion: 0.9.0\nlicense: GPLv3\n", want: "0.9.0"},
		{output: "timeout (GNU coreutils) 9.4\nCopyright (C) 2023\n", want: "9.4"},
		{output: "ripgrep 14.1.0 (rev e50df40a19)\n", want: "14.1.0"},
		{output: "Python 3.9.6\n", want: "3.9.6"},
		{output: "version 7\n", err: `no version in "version 7"`},
		{output: "", err: `no version in ""`},
	} {
		got, err := EmbeddedVersion(test.output)
		gotErr := ""
		if err != nil {
			gotErr = err.Error()
		}
		if got != test.want || gotErr != test.err {
			t.Errorf("EmbeddedVersion(%q) = %q, %q; want %q, %q", test.output, got, gotErr, test.want, test.err)
		}
	}
}
