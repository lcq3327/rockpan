package store

import (
	"context"
	"errors"
	"testing"

	"github.com/lcq3327/rockpan/core/errs"
)

func openUnionPoolTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("store.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestUnionPoolStoreCRUDAndDefaults(t *testing.T) {
	ctx := context.Background()
	st := openUnionPoolTestStore(t)

	membersRaw, err := MarshalUnionMembers([]UnionMember{
		{AccountID: "acc-1", RootPath: "", Priority: 1},
		{AccountID: "acc-2", RootPath: `media\movies\`, Priority: 2, ReadOnly: true},
	})
	if err != nil {
		t.Fatalf("MarshalUnionMembers failed: %v", err)
	}

	created, err := st.CreateUnionPool(ctx, UnionPool{
		Name:        "  主力影音池  ",
		MembersJSON: membersRaw,
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("CreateUnionPool failed: %v", err)
	}
	if created.ID == "" || created.Name != "主力影音池" {
		t.Fatalf("unexpected created pool: %+v", created)
	}
	if created.WritePolicy != UnionWriteMostFree || created.ReadPolicy != UnionReadAllMerge || !created.Enabled {
		t.Fatalf("unexpected default policies/enabled: %+v", created)
	}

	parsed, err := ParseUnionMembers(created.MembersJSON)
	if err != nil {
		t.Fatalf("ParseUnionMembers failed: %v", err)
	}
	if len(parsed) != 2 || parsed[0].RootPath != "/" || parsed[1].RootPath != "/media/movies" || !parsed[1].ReadOnly {
		t.Fatalf("unexpected normalized members: %+v", parsed)
	}

	got, err := st.GetUnionPool(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetUnionPool failed: %v", err)
	}
	if got.ID != created.ID || got.MembersJSON != created.MembersJSON {
		t.Fatalf("GetUnionPool mismatch: got=%+v want=%+v", got, created)
	}

	list, err := st.ListUnionPools(ctx)
	if err != nil {
		t.Fatalf("ListUnionPools failed: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("ListUnionPools mismatch: %+v", list)
	}

	updatedMembers, err := MarshalUnionMembers([]UnionMember{
		{AccountID: "acc-2", RootPath: "/docs", Priority: 1, ReadOnly: false},
	})
	if err != nil {
		t.Fatalf("MarshalUnionMembers(update) failed: %v", err)
	}
	updated, err := st.UpdateUnionPool(ctx, UnionPool{
		ID:          created.ID,
		Name:        "文档池",
		MembersJSON: updatedMembers,
		WritePolicy: UnionWriteRoundRobin,
		ReadPolicy:  UnionReadFirstFound,
		Enabled:     false,
	})
	if err != nil {
		t.Fatalf("UpdateUnionPool failed: %v", err)
	}
	if updated.Name != "文档池" || updated.WritePolicy != UnionWriteRoundRobin || updated.ReadPolicy != UnionReadFirstFound || updated.Enabled {
		t.Fatalf("UpdateUnionPool unexpected result: %+v", updated)
	}

	if err := st.DeleteUnionPool(ctx, created.ID); err != nil {
		t.Fatalf("DeleteUnionPool failed: %v", err)
	}
	if _, err := st.GetUnionPool(ctx, created.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	if err := st.DeleteUnionPool(ctx, created.ID); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}
}

func TestUnionPoolStoreValidationRejectsInvalidInputs(t *testing.T) {
	ctx := context.Background()
	st := openUnionPoolTestStore(t)

	validMembers, err := MarshalUnionMembers([]UnionMember{
		{AccountID: "acc-a", RootPath: "/", Priority: 1},
	})
	if err != nil {
		t.Fatalf("MarshalUnionMembers failed: %v", err)
	}

	cases := []struct {
		name string
		pool UnionPool
	}{
		{
			name: "empty_name",
			pool: UnionPool{Name: "   ", MembersJSON: validMembers, WritePolicy: UnionWriteMostFree, ReadPolicy: UnionReadAllMerge},
		},
		{
			name: "invalid_write_policy",
			pool: UnionPool{Name: "p1", MembersJSON: validMembers, WritePolicy: "random", ReadPolicy: UnionReadAllMerge},
		},
		{
			name: "invalid_read_policy",
			pool: UnionPool{Name: "p2", MembersJSON: validMembers, WritePolicy: UnionWriteFirstFit, ReadPolicy: "newest"},
		},
		{
			name: "empty_members_array",
			pool: UnionPool{Name: "p3", MembersJSON: "[]", WritePolicy: UnionWriteMostFree, ReadPolicy: UnionReadAllMerge},
		},
		{
			name: "bad_members_json",
			pool: UnionPool{Name: "p4", MembersJSON: "{not-json", WritePolicy: UnionWriteMostFree, ReadPolicy: UnionReadAllMerge},
		},
		{
			name: "empty_account_id",
			pool: UnionPool{Name: "p5", MembersJSON: `[{"account_id":" ","root_path":"/"}]`, WritePolicy: UnionWriteMostFree, ReadPolicy: UnionReadAllMerge},
		},
		{
			name: "dotdot_root_path",
			pool: UnionPool{Name: "p6", MembersJSON: `[{"account_id":"acc-a","root_path":"/foo/../bar"}]`, WritePolicy: UnionWriteMostFree, ReadPolicy: UnionReadAllMerge},
		},
		{
			name: "duplicate_account_root",
			pool: UnionPool{Name: "p7", MembersJSON: `[{"account_id":"acc-a","root_path":"/sub/"},{"account_id":"acc-a","root_path":"/sub"}]`, WritePolicy: UnionWriteMostFree, ReadPolicy: UnionReadAllMerge},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := st.CreateUnionPool(ctx, tc.pool); err == nil {
				t.Fatalf("case %s expected validation error, got nil", tc.name)
			}
		})
	}

	// 同账号不同 root_path 允许并存
	multiRoot, err := MarshalUnionMembers([]UnionMember{
		{AccountID: "acc-a", RootPath: "/alpha", Priority: 1},
		{AccountID: "acc-a", RootPath: "/beta", Priority: 2},
	})
	if err != nil {
		t.Fatalf("MarshalUnionMembers multi-root failed: %v", err)
	}
	if _, err := st.CreateUnionPool(ctx, UnionPool{
		Name:        "同盘双目录",
		MembersJSON: multiRoot,
		WritePolicy: UnionWriteFirstFit,
		ReadPolicy:  UnionReadAllMerge,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("expected distinct root_paths on same account to succeed, got %v", err)
	}

	// 更新不存在的 ID 应返回 ErrNotFound
	if _, err := st.UpdateUnionPool(ctx, UnionPool{
		ID:          "missing-id",
		Name:        "x",
		MembersJSON: validMembers,
		WritePolicy: UnionWriteMostFree,
		ReadPolicy:  UnionReadAllMerge,
	}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("expected ErrNotFound updating missing pool, got %v", err)
	}
}
