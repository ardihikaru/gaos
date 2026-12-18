# Repository task execution, final security triage

| Finding | Severity | Disposition | Change |
| --- | --- | --- | --- |
| Checkout-provided automatic instructions bypass the Blueprint | High | PROPOSE FIX | Reject Claude configuration in the checkout at provisioning and launch, and require the trusted Blueprint digest before submitting. |
| Worker checkout identity can reach the agent process | High | PROPOSE FIX | An isolated container receives only the task workspace and a temporary home, without the host sockets or SSH credentials. |
| A resumed session can select a different workspace | High | PROPOSE FIX | Require a stateless request with a fixed provider and task-bound proof of provisioned workspace access. |
| A formerly linked repository can retain execution authority | High | PROPOSE FIX | Recheck product and deployment eligibility before checkout and when claiming the move. |
| An unrestricted container can reach arbitrary external services | High | PROPOSE FIX | Disable container networking. A Unix-socket proxy permits only the exact supported provider and public Go module hosts. |
| A fine-grained token may hold privileges beyond the writer client | High | PROPOSE FIX | Use the operator-approved dedicated fine-grained token, select deployment destinations explicitly and confine the credential to the issue client. The current operational grant also has pull-request permission by operator choice. Use the separate existing reader for source branches. |
