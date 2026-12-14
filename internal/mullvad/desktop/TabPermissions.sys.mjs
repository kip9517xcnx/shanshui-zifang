// A zero timeout is tab lifetime (EXPIRE_SESSION_TAB), not a profile-wide grant.
export function setTabPermissions(context, origin, allowed) {
  const perms = Services.perms;
  const principal = Services.scriptSecurityManager.createContentPrincipal(
    Services.io.newURI(origin), context.originAttributes
  );
  for (const [key, type] of [
    ['camera', 'camera'], ['microphone', 'microphone'],
    ['geolocation', 'geo'], ['notifications', 'desktop-notification']
  ]) {
    perms.addFromPrincipalForBrowser(
      principal, type, allowed?.[key] ? perms.ALLOW_ACTION : perms.DENY_ACTION, context.browserId, 0
    );
  }
}
