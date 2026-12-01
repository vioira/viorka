-- Multiple subscriptions for the same member can contain the same listener.
-- Count that listener once and expose a conservative attribution timestamp.
CREATE VIEW quota_subscription_services AS
SELECT m.user_id, l.engine_id, l.service_id,
       MIN(CASE WHEN m.created_at > s.updated_at THEN m.created_at ELSE s.updated_at END) AS assigned_at
FROM member_subscriptions m
JOIN subscriptions s ON s.id=m.subscription_id
JOIN subscription_service_links l ON l.subscription_id=s.id
JOIN engines e ON e.id=l.engine_id AND e.node_id=l.node_id
WHERE l.invalidated=0 AND e.name IN ('xray','sing-box')
GROUP BY m.user_id,l.engine_id,l.service_id;
