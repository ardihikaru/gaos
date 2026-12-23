-- D-158 (docs/designs/re-review-labels.md): the labels of ailabels.go on a pull request, JSON lists.
-- labels is what the last read saw; labelsSeen is every one ever seen or added, so that GAOS does not put
-- back what a person took off.
CREATE PROPERTY PullRequest.labels IF NOT EXISTS     STRING;
CREATE PROPERTY PullRequest.labelsSeen IF NOT EXISTS STRING;
