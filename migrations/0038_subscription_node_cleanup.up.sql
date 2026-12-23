-- Keep invalidated services on existing nodes available for explicit re-selection.
UPDATE subscriptions
SET version=version+1, updated_at=strftime('%Y-%m-%dT%H:%M:%f000000Z','now')
WHERE id IN (
  SELECT l.subscription_id FROM subscription_service_links l
  WHERE NOT EXISTS (SELECT 1 FROM nodes n WHERE n.id=l.node_id)
);

DELETE FROM subscription_service_links
WHERE NOT EXISTS (SELECT 1 FROM nodes n WHERE n.id=subscription_service_links.node_id);
