-- D-168 (docs/designs/pr-size-labels.md): how large a pull request is. sizeOf is the head and the base it was
-- measured at, empty on a row from before; sizeSkipped says that its first review was left out because of its size.
CREATE PROPERTY PullRequest.sizeClass IF NOT EXISTS   STRING;
CREATE PROPERTY PullRequest.sizeLines IF NOT EXISTS   LONG;
CREATE PROPERTY PullRequest.sizeFiles IF NOT EXISTS   LONG;
CREATE PROPERTY PullRequest.sizeOf IF NOT EXISTS      STRING;
CREATE PROPERTY PullRequest.sizeSkipped IF NOT EXISTS BOOLEAN;
