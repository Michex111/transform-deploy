-- name: GetLiveVolume :one
select * from volumes where service_env_id = $1 and status <> 'removed';

-- name: LockLiveVolume :one
select * from volumes where service_env_id = $1 and status <> 'removed' for update;

-- name: InsertVolume :one
insert into volumes (org_id, service_env_id, host_id, name, mount_path, size_bytes)
values ($1, $2, $3, $4, $5, $6)
returning *;

-- name: AttachVolume :one
-- The disk is wanted: kept for good again, at the size and place the release asks for.
update volumes
set mount_path = $2, size_bytes = greatest(size_bytes, $3), host_id = $4, delete_after = null, remove_request = null, updated_at = now()
where id = $1 and status = 'active'
returning *;

-- name: RetainVolume :exec
-- The disk is no longer used: its data goes after the retention period, unless it is attached again first.
update volumes
set delete_after = coalesce(delete_after, $2), updated_at = now()
where service_env_id = $1 and status = 'active';

-- name: KeepVolume :exec
update volumes set delete_after = null, updated_at = now() where service_env_id = $1 and status = 'active';

-- name: DeleteVolumeNow :one
update volumes set delete_after = now(), updated_at = now() where service_env_id = $1 and status = 'active' returning *;

-- name: SetVolumeUsage :exec
update volumes set used_bytes = $2, used_at = $3, warn_level = $4 where id = $1 and status = 'active';

-- name: ListVolumesOnHost :many
select * from volumes where host_id = $1 and status = 'active';

-- name: ListVolumesDue :many
select * from volumes
where status <> 'removed' and delete_after is not null and delete_after <= $1
order by delete_after
limit 50;

-- name: MarkVolumeRemoving :exec
update volumes set status = 'removing', remove_request = $2, updated_at = now() where id = $1;

-- name: MarkVolumeRemoved :exec
update volumes set status = 'removed', updated_at = now() where id = $1;

-- name: RetryVolumeRemoval :exec
-- The host could not remove it (it may still be in use): try again after a while.
update volumes set status = 'active', remove_request = null, delete_after = $2, updated_at = now() where id = $1;
