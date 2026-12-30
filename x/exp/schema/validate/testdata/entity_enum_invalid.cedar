permit (
    principal in Status::"active",
    action == Action::"view",
    resource
) when { principal.status == Status::"inactive" };

permit (
    principal in Status::"bogus",
    action == Action::"view",
    resource
);

permit (
    principal,
    action == Action::"view",
    resource
) when { principal.status == Status::"bogus" };

permit (
    principal == Status::"bogus",
    action == Action::"check",
    resource
);

permit (
    principal,
    action == Action::"view",
    resource
) when { principal.status == Status::"o'k" };

// The conditions aren't typechecked because no request matches the scope.
permit (
    principal == Document::"doc1",
    action == Action::"view",
    resource
) when { resource == Status::"bogus" };

// Each occurrence is reported.
permit (
    principal,
    action == Action::"view",
    resource
) when { principal.status == Status::"bogus" || principal.status == Status::"bogus" };

// Type errors involving the undeclared entity are still reported.
permit (
    principal,
    action == Action::"view",
    resource
) when { Status::"bogus".missing };

permit (
    principal,
    action == Action::"view",
    resource
) when { false && principal.status == Status::"bogus" };
