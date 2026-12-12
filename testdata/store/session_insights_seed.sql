-- Newer hidden and archived rows count towards usage, as do auxiliary routes.
INSERT INTO sessions(id,source,created_source,model,billing_provider,started_at,ended_at,
    message_count,tool_call_count,input_tokens,output_tokens,cache_read_tokens,cache_write_tokens,
    api_call_count,estimated_cost_usd,actual_cost_usd,cost_status,archived,hidden)
VALUES
('test-notable-session','cli',NULL,'openai/gpt-4o','openai',1782604800,1782608501,1200,7,12346,507,1500,20,2,0.358,0.275,'estimated',0,0),
('new-local','local','cli','gpt-5.4','openai-codex',1782691200,1782691261,6,1,100,50,0,0,1,0,0,NULL,1,0),
('tiny-cost','discord',NULL,'custom-model','custom',1782777600,NULL,3,1,10,1,0,0,1,0.000041,0,NULL,0,1),
('lost-clock','discord',NULL,'unknown','unpriced',1782778600,'bad-date',1,0,121,22,100,0,1,0,0,NULL,0,0);
INSERT INTO session_model_usage(session_id,model,billing_provider,task,api_call_count,input_tokens,
    output_tokens,cache_read_tokens,cache_write_tokens,estimated_cost_usd,actual_cost_usd,cost_status)
VALUES
('test-notable-session','gpt-4o','openai','chat',1,5000,201,1200,10,0.174,0.12,'estimated'),
('test-notable-session','claude-sonnet-4-5','anthropic','title',1,100,30,0,0,0,0,NULL);
INSERT INTO messages(session_id,role,content,timestamp,tool_name,tool_calls) VALUES
('test-notable-session','user','hello',1782604801,NULL,NULL),
('test-notable-session','assistant','',1782604802,NULL,'[{"function":{"name":"skill_view","arguments":"{\"name\":\"review\"}"}},{"function":{"name":"skill_view","arguments":{"name":"test"}}},{"function":{"name":"skill_manage","arguments":{"name":"review"}}}]'),
('test-notable-session','tool','ok',1782604803,'skill_view',NULL),
('test-notable-session','assistant','',1782604804,NULL,'[{"function":{"name":"skill_view","arguments":{"name":"review"}}},{"function":{"name":"skill_manage","arguments":{"name":"test"}}}]'),
('new-local','tool','ok',1782691201,'skill_view',NULL),
('tiny-cost','assistant','bad payload',1782777601,NULL,'[invalid]');
