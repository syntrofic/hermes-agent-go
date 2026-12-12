INSERT INTO sessions(id,source,started_at,session_key,profile_name,origin_json) VALUES
 ('old-one','local',1,'agent:main:local:dm:old-one','default','{"profile":"default"}'),
 ('renamed','local',2,'agent:work:local:dm:renamed','work',NULL);
INSERT INTO state_meta(key,value) VALUES
 ('gateway.local_policy.v1:renamed','{"route":"agent:main:local:dm:renamed","entry":{"session_key":"agent:main:local:dm:renamed","origin":{"profile":"default"}}}');
INSERT INTO gateway_routing(scope,session_key,entry_json,updated_at) VALUES
 ('','agent:main:local:dm:old-one','{"session_key":"agent:main:local:dm:old-one","origin":{"profile":"default"}}',2),
 ('bot','agent:work:telegram:dm:65','{"id":"move-me"}',3);
CREATE TABLE IF NOT EXISTS telegram_dm_topic_bindings(profile_name TEXT,chat_id TEXT,thread_id TEXT,session_key TEXT);
INSERT INTO telegram_dm_topic_bindings(profile_name,chat_id,thread_id,session_key) VALUES ('default','65','9','agent:work:telegram:dm:65');
