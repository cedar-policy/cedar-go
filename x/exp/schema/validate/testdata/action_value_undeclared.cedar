permit (
    principal,
    action == Action::"read",
    resource
) when { principal.primary == context.via };
