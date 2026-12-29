package runner

import (
	"strings"
	"testing"
)

func TestBranchName(t *testing.T) {
	for task, want := range map[string]string{
		"Fix the login page":                                 "crewhatch/fix-the-login-page-0a1b2c",
		"../../etc; rm -x $(y)":                              "crewhatch/etc-rm-x-y-0a1b2c",
		"लॉगिन ठीक करो":                                      "crewhatch/job-0a1b2c",
		"Trim spaces around the name in greet.js.\nCheck it": "crewhatch/trim-spaces-around-the-name-in-greet-0a1b2c",
	} {
		if got := branchName(task, "0a1b2c3d-0000-0000-0000-000000000000"); got != want {
			t.Errorf("%q: got %s, want %s", task, got, want)
		}
	}
}

func TestServerAddressMustBePrivate(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://chat.example.com/": true, "http://localhost:8080": true,
		"http://chat.example.com": false, "chat.example.com": false, "ftp://x": false,
	} {
		if _, err := CheckServer(raw); (err == nil) != ok {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestReadCodex(t *testing.T) {
	var got []string
	for _, line := range strings.Split(`{"type":"thread.started","thread_id":"1"}
{"type":"item.started","item":{"id":"0","type":"command_execution","command":"ls","status":"in_progress"}}
{"type":"item.completed","item":{"id":"0","type":"command_execution","command":"/bin/bash -lc \"ls -a\"","exit_code":2,"status":"failed"}}
{"type":"item.completed","item":{"id":"1","type":"file_change","changes":[{"path":"a.go","kind":"update"}],"status":"completed"}}
{"type":"item.completed","item":{"id":"2","type":"agent_message","text":"Done."}}
not json
{"type":"turn.failed","error":{"message":"limit reached"}}`, "\n") {
		events, last, failed := readCodex([]byte(line))
		for _, e := range events {
			got = append(got, e.Kind+":"+e.Text)
		}
		if last != "" {
			got = append(got, "last:"+last)
		}
		if failed != "" {
			got = append(got, "failed:"+failed)
		}
	}
	want := "tool:Ran ls -a|error:It ended with code 2|tool:Edited a.go|text:Done.|last:Done.|failed:limit reached"
	if strings.Join(got, "|") != want {
		t.Fatalf("got  %s\nwant %s", strings.Join(got, "|"), want)
	}
}

func TestTidyHidesFolders(t *testing.T) {
	got := tidy("Edited /home/asha/.config/crewhatch/jobs/1/src/a.go from /home/asha/x", "/home/asha/.config/crewhatch/jobs/1", "/home/asha")
	if got != "Edited src/a.go from ~/x" {
		t.Fatal(got)
	}
}
