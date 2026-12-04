package main

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The unit source gitlab-pipeline (D-117, docs/designs/gitlab-forge.md §4.8): the
// watch's SHA is the merge request's last head commit. GAOS reads the newest
// pipeline that ran that SHA for this MR -- a branch pipeline (push, ref the
// source branch) or a detached MR pipeline (merge_request_event, ref
// refs/merge-requests/<iid>/head); both test the same tree -- then the job named
// CheckName in it, and on a failure the pipeline's test report. Nothing runs on
// GAOS's hosts. A missing, unread or inconclusive job is never a pass.

const (
	glUnitPipelinesPage = 20      // pipelines of one SHA read per poll
	glUnitOlderChecked  = 3       // older failed pipelines read for the superseded note
	glUnitOutputMax     = 4 << 10 // a failed case's system_output, after the egress screen
	glUnitWithheld      = "(withheld: the output matched a secret detector)"
	// The two notes of §4.8: the verdict stands, the history is not hidden.
	glUnitRetriedNote    = "retried-after-failure"
	glUnitSupersededNote = "superseded-after-failure"
)

type glPipeline struct {
	ID     int64  `json:"id"`
	SHA    string `json:"sha"`
	Ref    string `json:"ref"`
	Source string `json:"source"`
	Status string `json:"status"`
}

type glJob struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type glTestCase struct {
	Status       string `json:"status"`
	Name         string `json:"name"`
	Classname    string `json:"classname"`
	File         string `json:"file"`
	SystemOutput string `json:"system_output"`
}

type glTestReport struct {
	TotalCount  int `json:"total_count"`
	FailedCount int `json:"failed_count"`
	ErrorCount  int `json:"error_count"`
	TestSuites  []struct {
		Name      string       `json:"name"`
		TestCases []glTestCase `json:"test_cases"`
	} `json:"test_suites"`
}

// unitPipelines is the pipelines of sha that belong to the MR (source branch or
// its MR head ref), newest first.
func (c *glClient) unitPipelines(ctx context.Context, owner, repo, sha, sourceBranch string, iid int) ([]glPipeline, error) {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return nil, err
	}
	var all []glPipeline
	q := url.Values{"sha": {sha}, "order_by": {"id"}, "sort": {"desc"}, "per_page": {strconv.Itoa(glUnitPipelinesPage)}}
	if err := c.get(ctx, pp+"/pipelines", q, &all); err != nil {
		return nil, err
	}
	mrRef := "refs/merge-requests/" + strconv.Itoa(iid) + "/head"
	var keep []glPipeline
	for _, p := range all {
		if !strings.EqualFold(p.SHA, sha) {
			continue
		}
		if (p.Source == "push" && p.Ref == sourceBranch) || (p.Source == "merge_request_event" && p.Ref == mrRef) {
			keep = append(keep, p)
		}
	}
	sort.Slice(keep, func(a, b int) bool { return keep[a].ID > keep[b].ID })
	return keep, nil
}

// unitJobs is the attempts of the job named name in a pipeline, oldest first
// (retried attempts included: a retry is a new job id).
func (c *glClient) unitJobs(ctx context.Context, owner, repo string, pipeline int64, name string) ([]glJob, error) {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return nil, err
	}
	var jobs []glJob
	q := url.Values{"include_retried": {"true"}, "per_page": {"100"}}
	if err := c.get(ctx, pp+"/pipelines/"+strconv.FormatInt(pipeline, 10)+"/jobs", q, &jobs); err != nil {
		return nil, err
	}
	var out []glJob
	for _, j := range jobs {
		if j.Name == name {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out, nil
}

// unitTestReport is a pipeline's JUnit report; ok is false when it has none.
func (c *glClient) unitTestReport(ctx context.Context, owner, repo string, pipeline int64) (glTestReport, bool, error) {
	pp, err := c.projectPath(ctx, owner, repo)
	if err != nil {
		return glTestReport{}, false, err
	}
	var r glTestReport
	if err := c.get(ctx, pp+"/pipelines/"+strconv.FormatInt(pipeline, 10)+"/test_report", nil, &r); err != nil {
		var ge *ghError
		if errors.As(err, &ge) && ge.Status == 404 {
			return glTestReport{}, false, nil
		}
		return glTestReport{}, false, err
	}
	return r, r.TotalCount > 0, nil
}

// glUnitAnnotations turns a test report into the annotations unitScreen reads: the
// total notice (the tests ran) and one failure per failed or errored case. A
// case's output is cut to 4 KiB and withheld whole when an egress detector fires.
func glUnitAnnotations(r glTestReport) []ghAnnotation {
	anns := []ghAnnotation{{AnnotationLevel: "notice", Title: unitTotalTitle, Message: strconv.Itoa(r.TotalCount)}}
	for _, s := range r.TestSuites {
		for _, tc := range s.TestCases {
			if tc.Status != "failed" && tc.Status != "error" {
				continue
			}
			anns = append(anns, ghAnnotation{AnnotationLevel: "failure", Title: tc.Name, Path: tc.File,
				Message: glUnitOutput(tc.SystemOutput)})
		}
	}
	return anns
}

// glUnitOutput is §4.8's screen of a failed case's output: through the egress
// detectors first, then cut to 4 KiB.
func glUnitOutput(s string) string {
	if screenBody(s) {
		return glUnitWithheld
	}
	return capBytes(s, glUnitOutputMax)
}

// unitCheckGitLab reads one watch under gitlab-pipeline and ends or delays it.
func (p *fixPRPoller) unitCheckGitLab(ctx context.Context, m Master, w UnitWatch, age time.Duration, now time.Time) {
	owner, repo, ok := ghOwnerRepo(w.Repo)
	gl := p.fg.gitlab()
	if !ok || forgeOf(owner, repo) != forgeGitLab || gl == nil {
		p.unitFinish(ctx, m, w, UnitInconclusive, nil, nil)
		return
	}
	pr, err := gl.pullRequest(ctx, owner, repo, w.PR)
	if err != nil {
		p.unitReadFailed(ctx, w, age, err, now)
		return
	}
	pipes, err := gl.unitPipelines(ctx, owner, repo, w.SHA, pr.Head.Ref, w.PR)
	if err != nil {
		p.unitReadFailed(ctx, w, age, err, now)
		return
	}
	w.Reads++
	if len(pipes) == 0 {
		p.unitNoRun(ctx, m, w, age, now)
		return
	}
	pipe := pipes[0]
	jobs, err := gl.unitJobs(ctx, owner, repo, pipe.ID, m.UnitChecks.Name())
	if err != nil {
		p.unitReadFailed(ctx, w, age, err, now)
		return
	}
	if len(jobs) == 0 {
		p.unitFinish(ctx, m, w, UnitInconclusive, nil, nil)
		return
	}
	latest := jobs[len(jobs)-1]
	var notes []string
	for _, j := range jobs[:len(jobs)-1] {
		if j.Status == "failed" {
			notes = append(notes, glUnitRetriedNote)
			break
		}
	}
	if p.glOlderFailed(ctx, gl, owner, repo, pipes[1:], m.UnitChecks.Name()) {
		notes = append(notes, glUnitSupersededNote)
	}
	switch glUnitState(latest.Status) {
	case "wait":
		if age >= unitGiveUpAfter {
			p.unitFinish(ctx, m, w, UnitInconclusive, nil, nil)
			return
		}
		p.unitDelay(ctx, w, now.Add(unitWait(age)))
	case "passed":
		p.unitFinish(ctx, m, w, UnitPassed, nil, &UnitPassIn{RunID: pipe.ID})
		if len(notes) > 0 {
			// The pass stands; the history behind it is said, not hidden (§4.8).
			p.logf("unit checks: %s passed (%s)", w.Key, strings.Join(notes, ", "))
			p.unitSay(ctx, m.ID, w.PR, "unit tests on a merge passed only after an earlier failure ("+strings.Join(notes, ", ")+")", "")
		}
	case "failed":
		report, has, err := gl.unitTestReport(ctx, owner, repo, pipe.ID)
		if err != nil {
			p.unitReadFailed(ctx, w, age, err, now)
			return
		}
		if !has {
			p.logf("unit checks: %s failed without a test report: the job did not report", w.Key)
			p.unitFinish(ctx, m, w, UnitInconclusive, nil, nil)
			p.unitDaily(ctx, m, w.PR, "the unit-test job failed without a JUnit report (is artifacts:reports:junit set?)", now)
			return
		}
		in, _, withheld := unitScreen(glUnitAnnotations(report), "unit tests failed", "job "+m.UnitChecks.Name())
		if withheld {
			p.unitFinish(ctx, m, w, "refused:withheld", nil, nil)
			p.unitSay(ctx, m.ID, w.PR, "unit-test failures on a merge were all withheld; nothing filed", "")
			return
		}
		in.RunID = pipe.ID
		if len(notes) > 0 && in.Build {
			in.Summary = capBytes(strings.TrimSpace(in.Summary+" ("+strings.Join(notes, ", ")+")"), unitSummaryMax)
		}
		p.unitFinish(ctx, m, w, UnitFailed, &in, nil)
	default:
		p.unitFinish(ctx, m, w, UnitInconclusive, nil, nil)
	}
}

// glUnitState maps a GitLab job status to the poll's step (§4.8 table).
func glUnitState(status string) string {
	switch status {
	case "created", "pending", "running", "waiting_for_resource", "preparing", "scheduled":
		return "wait"
	case "success":
		return "passed"
	case "failed":
		return "failed"
	}
	return "inconclusive" // canceled, skipped, manual, anything else
}

// glOlderFailed reports whether an older pipeline of the same SHA failed the job:
// the newest pipeline decides, and this is only the note (§4.8).
func (p *fixPRPoller) glOlderFailed(ctx context.Context, gl *glClient, owner, repo string, older []glPipeline, name string) bool {
	checked := 0
	for _, op := range older {
		if op.Status != "failed" {
			continue
		}
		if checked == glUnitOlderChecked {
			return false
		}
		checked++
		jobs, err := gl.unitJobs(ctx, owner, repo, op.ID, name)
		if err != nil {
			continue
		}
		for _, j := range jobs {
			if j.Status == "failed" {
				return true
			}
		}
	}
	return false
}
