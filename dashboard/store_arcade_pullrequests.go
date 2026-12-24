package main

import (
	"context"
	"encoding/json"
)

// The PullRequest vertex (schema/18-pull-requests.sql, D-092): written in the transaction of the
// change that touched it, read once at boot.

func (s *ArcadeStore) writePullRequest(ctx context.Context, tx *ArcadeTx, p PullRequest) error {
	return s.upsert(ctx, tx, "PullRequest", p.Key, map[string]any{
		"productId": p.ProductID, "repo": p.Repo, "number": p.Number, "kind": p.Kind, "state": p.State,
		"title": p.Title, "author": p.Author, "headRef": p.HeadRef, "baseRef": p.BaseRef,
		"taskId": p.TaskID, "qaJob": p.QAJob, "qaCase": p.QACase, "qaLink": p.QALink,
		"openedAt": p.OpenedAt, "checkedAt": p.CheckedAt,
		"taskCode": p.TaskCode, "links": refsJSON(p.Links), "bundleKey": p.BundleKey,
		"bundledAt": p.BundledAt, "alerted": p.Alerted, "templateSeen": p.TemplateSeen,
		"qaSha": p.QASha, "qaNote": p.QANote, "finalAt": p.FinalAt, // D-103, schema/20
		"capSkippedAt": p.CapSkippedAt, // D-120, schema/25
		// D-132, schema/26
		"mergeNote": p.MergeNote, "mergeCode": p.MergeCode, "confirmHash": p.ConfirmHash,
		"confirmPerson": p.ConfirmPerson, "confirmExpires": p.ConfirmExpires, "confirmUsedAt": p.ConfirmUsedAt,
		"confirmOutcome": p.ConfirmOutcome, "confirmTask": p.ConfirmTask,
		"labels": refsJSON(p.Labels), "labelsSeen": refsJSON(p.LabelsSeen), // D-158, schema/33
		// D-168, schema/35
		"sizeClass": p.SizeClass, "sizeLines": p.SizeLines, "sizeFiles": p.SizeFiles, "sizeOf": p.SizeOf, "sizeSkipped": p.SizeSkipped,
	})
}

func (s *ArcadeStore) deletePullRequest(ctx context.Context, tx *ArcadeTx, key string) error {
	return s.run(ctx, tx, "DELETE FROM PullRequest WHERE id = :id AND tenantId = :t",
		map[string]any{"id": key, "t": s.tenant})
}

func (s *ArcadeStore) loadPullRequests(ctx context.Context) ([]PullRequest, error) {
	var rows []struct {
		ID        string `json:"id"`
		ProductID string `json:"productId"`
		Repo      string `json:"repo"`
		Number    int    `json:"number"`
		Kind      string `json:"kind"`
		State     string `json:"state"`
		Title     string `json:"title"`
		Author    string `json:"author"`
		HeadRef   string `json:"headRef"`
		BaseRef   string `json:"baseRef"`
		TaskID    string `json:"taskId"`
		QAJob     string `json:"qaJob"`
		QACase    string `json:"qaCase"`
		QALink    string `json:"qaLink"`
		OpenedAt  int64  `json:"openedAt"`
		CheckedAt int64  `json:"checkedAt"`
		TaskCode  string `json:"taskCode"`
		Links     string `json:"links"`
		BundleKey string `json:"bundleKey"`
		BundledAt int64  `json:"bundledAt"`
		Alerted   string `json:"alerted"`
		Seen      bool   `json:"templateSeen"`
		QASha     string `json:"qaSha"`
		QANote    string `json:"qaNote"`
		FinalAt   int64  `json:"finalAt"`
		CapAt     int64  `json:"capSkippedAt"`
		MergeNote string `json:"mergeNote"`
		MergeCode string `json:"mergeCode"`
		CHash     string `json:"confirmHash"`
		CPerson   string `json:"confirmPerson"`
		CExpires  int64  `json:"confirmExpires"`
		CUsedAt   int64  `json:"confirmUsedAt"`
		COutcome  string `json:"confirmOutcome"`
		CTask     string `json:"confirmTask"`
		Labels    string `json:"labels"`
		LblSeen   string `json:"labelsSeen"`
		SizeClass string `json:"sizeClass"`
		SizeLines int    `json:"sizeLines"`
		SizeFiles int    `json:"sizeFiles"`
		SizeOf    string `json:"sizeOf"`
		SizeSkip  bool   `json:"sizeSkipped"`
	}
	if err := s.arc.Query(ctx,
		`SELECT id, productId, repo, number, kind, state, title, author, headRef, baseRef, taskId,
		        qaJob, qaCase, qaLink, openedAt, checkedAt, taskCode, links, bundleKey, bundledAt,
		        alerted, templateSeen, qaSha, qaNote, finalAt, capSkippedAt,
		        mergeNote, mergeCode, confirmHash, confirmPerson, confirmExpires, confirmUsedAt,
		        confirmOutcome, confirmTask, labels, labelsSeen,
		        sizeClass, sizeLines, sizeFiles, sizeOf, sizeSkipped
		 FROM PullRequest WHERE tenantId = :t ORDER BY id`,
		map[string]any{"t": s.tenant}, &rows); err != nil {
		return nil, err
	}
	out := make([]PullRequest, 0, len(rows))
	for _, r := range rows {
		out = append(out, PullRequest{Key: r.ID, ProductID: r.ProductID, Repo: r.Repo, Number: r.Number,
			Kind: r.Kind, State: r.State, Title: r.Title, Author: r.Author, HeadRef: r.HeadRef,
			BaseRef: r.BaseRef, TaskID: r.TaskID, QAJob: r.QAJob, QACase: r.QACase, QALink: r.QALink,
			OpenedAt: r.OpenedAt, CheckedAt: r.CheckedAt, TaskCode: r.TaskCode, BundleKey: r.BundleKey,
			BundledAt: r.BundledAt, Alerted: r.Alerted, TemplateSeen: r.Seen,
			QASha: r.QASha, QANote: r.QANote, FinalAt: r.FinalAt, CapSkippedAt: r.CapAt,
			MergeNote: r.MergeNote, MergeCode: r.MergeCode, ConfirmHash: r.CHash, ConfirmPerson: r.CPerson,
			ConfirmExpires: r.CExpires, ConfirmUsedAt: r.CUsedAt, ConfirmOutcome: r.COutcome, ConfirmTask: r.CTask,
			SizeClass: r.SizeClass, SizeLines: r.SizeLines, SizeFiles: r.SizeFiles, SizeOf: r.SizeOf, SizeSkipped: r.SizeSkip})
		if r.Links != "" {
			_ = json.Unmarshal([]byte(r.Links), &out[len(out)-1].Links)
		}
		if r.Labels != "" {
			_ = json.Unmarshal([]byte(r.Labels), &out[len(out)-1].Labels)
		}
		if r.LblSeen != "" {
			_ = json.Unmarshal([]byte(r.LblSeen), &out[len(out)-1].LabelsSeen)
		}
	}
	return out, nil
}
