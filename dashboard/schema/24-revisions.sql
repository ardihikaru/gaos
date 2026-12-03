-- 24 · The revision loop (D-112; docs/designs/pr-revision-loop.md §4.1).
--
-- A revision round is a review defect whose case id starts with "revise:". It
-- records the review ids it answered, so the next pr.reviewed event knows what is
-- handled; its FixPR records when its closing writes (the push comment, the next
-- review or the cap notice) are done. CREATE ... IF NOT EXISTS is idempotent.
CREATE PROPERTY Defect.reviseReviews IF NOT EXISTS STRING;
CREATE PROPERTY FixPR.reviseDone     IF NOT EXISTS BOOLEAN;
