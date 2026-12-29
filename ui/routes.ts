// All IPv4 traffic is routed into the tunnel, but IPv6 is not.
export function onlyIPv4(allowedIPs: string): boolean {
  const routes = allowedIPs.split(',').map(route => route.trim());
  return routes.includes('0.0.0.0/0') && !routes.includes('::/0');
}
