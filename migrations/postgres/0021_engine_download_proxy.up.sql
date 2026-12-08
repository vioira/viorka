ALTER TABLE nodes ADD COLUMN engine_download_proxy_capable INTEGER NOT NULL DEFAULT 0 CHECK(engine_download_proxy_capable IN (0,1));

CREATE INDEX engine_operation_history ON engine_operations(engine_id,operation,revision DESC,task_id);
CREATE INDEX relay_binding_route ON relay_public_bindings(route_id);
CREATE INDEX port_allocation_public_port ON port_allocations(public_port,transport);
