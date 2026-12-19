package setup

import (
	"errors"
	"reflect"
	"testing"

	"app/src/api/kitsu"
	"app/src/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func reviewerResolutionTestDB(t *testing.T) (*gorm.DB, model.Project) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Project{}, &model.UserMap{}, &model.ProjectUserMap{}, &model.ProjectReviewerTarget{}, &model.ProductionForumConfig{}, &model.ProductionForumRoute{}, &model.ProductionForumStatusRole{}, &model.ProductionForumTag{}, &model.ForumBaseline{}, &model.ForumTask{}); err != nil {
		t.Fatal(err)
	}
	project := model.Project{KitsuProjectID: "production-1", DiscordGuildID: "123456789012345600"}
	if err := db.Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	return db, project
}

func reviewerTestGuildMember(id, username, globalName, nickname string) DiscordGuildMember {
	member := DiscordGuildMember{Nick: nickname}
	member.User.ID = id
	member.User.Username = username
	member.User.GlobalName = globalName
	return member
}

// reviewerTestRoute seeds a forum route for the Task Type and returns the
// forum channel used as the delivery destination.
func seedReviewerForumRoute(t *testing.T, db *gorm.DB, project model.Project, taskTypeID string) string {
	t.Helper()
	settings := reviewerBrowserForumSettings(project.KitsuProjectID, project.DiscordGuildID, []model.ProductionForumRoute{
		{ProductionID: project.KitsuProjectID, TaskTypeID: taskTypeID, TaskTypeName: "Compositing", ForumChannelID: "123456789012345608", ForumChannelName: "review"},
	})
	if err := model.SaveProductionForumSettings(db, settings); err != nil {
		t.Fatal(err)
	}
	return "123456789012345608"
}

func installReviewerResolutionReaders(t *testing.T, resolution kitsu.ProjectTaskTypeSupervisorResolution, resolutionErr error, members []DiscordGuildMember, memberErr error, roles []DiscordGuildRole, roleErr error) {
	t.Helper()
	if resolutionErr == nil && resolution.TaskType.ID == "" {
		resolution.TaskType = kitsu.TaskType{ID: "task-1", DepartmentID: "department-1"}
	}
	oldResolution := reviewerProductionResolutionReader
	oldMembers := reviewerGuildMembersReader
	oldRoles := reviewerGuildRolesReader
	oldEvidence := forumReviewerRoleEvidenceReader
	reviewerProductionResolutionReader = func(_, _, _, _ string) (kitsu.ProjectTaskTypeSupervisorResolution, error) {
		return resolution, resolutionErr
	}
	reviewerGuildMembersReader = func(_, _ string) ([]DiscordGuildMember, error) { return members, memberErr }
	reviewerGuildRolesReader = func(_, _ string) ([]DiscordGuildRole, error) { return roles, roleErr }
	forumReviewerRoleEvidenceReader = func(guildID, channelID, _ string) (reviewerRoleSendEvidence, error) {
		return reviewerRoleSendEvidence{GuildID: guildID, ChannelID: channelID, BotID: "123456789012345603", PermissionsKnown: true}, nil
	}
	t.Cleanup(func() {
		reviewerProductionResolutionReader = oldResolution
		reviewerGuildMembersReader = oldMembers
		reviewerGuildRolesReader = oldRoles
		forumReviewerRoleEvidenceReader = oldEvidence
	})
}

func TestResolveForumWFAReviewerTargetsExplicitReplacesSupervisors(t *testing.T) {
	db, project := reviewerResolutionTestDB(t)
	seedReviewerForumRoute(t, db, project, "task-1")
	team := []kitsu.Person{
		{ID: "person-auto", Active: true, Role: "manager", Position: "Supervisor", FirstName: "Auto"},
		{ID: "person-role-only", Active: true, Role: "supervisor", ProjectRole: "supervisor", Position: "Lead", FirstName: "RoleOnly"},
		{ID: "person-override", Active: true, Role: "artist", ProjectRole: "artist", FirstName: "Override"},
		{ID: "person-stale-guild", Active: true, Role: "artist", ProjectRole: "artist", FirstName: "Stale"},
	}
	if err := db.Create(&model.UserMap{KitsuID: "person-auto", KitsuName: "Auto", DiscordID: "123456789012345601"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserMap{KitsuID: "person-role-only", KitsuName: "RoleOnly", DiscordID: "123456789012345606"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserMap{KitsuID: "person-override", KitsuName: "Override", DiscordID: "123456789012345602"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserMap{KitsuID: "person-stale-guild", KitsuName: "Stale", DiscordID: "123456789012345603"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, target := range []model.ProjectReviewerTarget{
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetUser, DiscordID: "123456789012345602"},
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetUser, DiscordID: "123456789012345603"},
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetRole, DiscordID: "123456789012345604"},
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetRole, DiscordID: project.DiscordGuildID},
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetRole, DiscordID: "123456789012345605"},
	} {
		if err := db.Create(&target).Error; err != nil {
			t.Fatal(err)
		}
	}
	resolution := kitsu.ProjectTaskTypeSupervisorResolution{Team: team, Supervisors: []kitsu.Person{{ID: "person-auto"}, {ID: "person-role-only"}}}
	members := []DiscordGuildMember{
		reviewerTestGuildMember("123456789012345601", "", "", ""),
		reviewerTestGuildMember("123456789012345602", "", "", ""),
		reviewerTestGuildMember("123456789012345606", "", "", ""),
	}
	installReviewerResolutionReaders(t, resolution, nil, members, nil, []DiscordGuildRole{
		{ID: "123456789012345604", Name: "Reviewers", Mentionable: true},
		{ID: "123456789012345605", Name: "Quiet", Mentionable: false},
	}, nil)
	got, err := ResolveForumWFAReviewerTargets(db, "https://kitsu.example.test", "kitsu-token", "discord-token", project.KitsuProjectID, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []model.ProjectReviewerTarget{
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetRole, DiscordID: "123456789012345604"},
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetUser, DiscordID: "123456789012345602"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("targets=%+v want=%+v", got, want)
	}
}

func TestResolveForumWFAReviewerTargetsAllowsNonmentionableRoleOnlyWhenBotCanMention(t *testing.T) {
	db, project := reviewerResolutionTestDB(t)
	seedReviewerForumRoute(t, db, project, "task-1")
	if err := db.Create(&model.ProjectReviewerTarget{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetRole, DiscordID: "123456789012345604"}).Error; err != nil {
		t.Fatal(err)
	}
	installReviewerResolutionReaders(t, kitsu.ProjectTaskTypeSupervisorResolution{}, nil, nil, nil, []DiscordGuildRole{{ID: "123456789012345604", Name: "Quiet", Mentionable: false}}, nil)
	oldEvidence := forumReviewerRoleEvidenceReader
	canMentionRoles := true
	forumReviewerRoleEvidenceReader = func(guildID, channelID, _ string) (reviewerRoleSendEvidence, error) {
		return reviewerRoleSendEvidence{GuildID: guildID, ChannelID: channelID, BotID: "123456789012345603", PermissionsKnown: true, CanMentionRoles: canMentionRoles}, nil
	}
	t.Cleanup(func() { forumReviewerRoleEvidenceReader = oldEvidence })
	got, err := ResolveForumWFAReviewerTargets(db, "https://kitsu.example.test", "kitsu-token", "discord-token", project.KitsuProjectID, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].TargetKind != model.ReviewerTargetRole || got[0].DiscordID != "123456789012345604" {
		t.Fatalf("Bot-mentionable non-mentionable Role did not resolve: %+v", got)
	}
	canMentionRoles = false
	got, err = ResolveForumWFAReviewerTargets(db, "https://kitsu.example.test", "kitsu-token", "discord-token", project.KitsuProjectID, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("Role that became ineligible after a permission change was still resolved: %+v", got)
	}
}

func TestResolveForumWFAReviewerTargetsRequiresGlobalLinkAndCurrentGuildMembership(t *testing.T) {
	db, project := reviewerResolutionTestDB(t)
	if err := db.Create(&model.ProjectUserMap{ProjectID: project.ID, KitsuName: "Legacy", DiscordUserID: "123456789012345601"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserMap{KitsuID: "person-not-member", KitsuName: "Stale Guild", DiscordID: "123456789012345602"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ProjectReviewerTarget{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetUser, DiscordID: "123456789012345601"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ProjectReviewerTarget{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetUser, DiscordID: "123456789012345602"}).Error; err != nil {
		t.Fatal(err)
	}
	team := []kitsu.Person{{ID: "person-legacy", Active: true, FirstName: "Legacy"}}
	resolution := kitsu.ProjectTaskTypeSupervisorResolution{Team: team}
	members := []DiscordGuildMember{
		reviewerTestGuildMember("123456789012345601", "", "", ""),
		reviewerTestGuildMember("123456789012345602", "", "", ""),
	}
	installReviewerResolutionReaders(t, resolution, nil, members, nil, nil, nil)
	got, err := ResolveForumWFAReviewerTargets(db, "https://kitsu.example.test", "kitsu-token", "discord-token", project.KitsuProjectID, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("legacy project mapping or stale Guild user was accepted: %+v", got)
	}
}

func TestDepartmentlessTaskTypeExplicitTargetsWinOverPositionSupervisor(t *testing.T) {
	db, project := reviewerResolutionTestDB(t)
	seedReviewerForumRoute(t, db, project, "task-1")
	if err := db.Create(&model.UserMap{KitsuID: "person-pos", KitsuName: "Pos Supervisor", DiscordID: "123456789012345601"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserMap{KitsuID: "person-role", KitsuName: "Role Lead", DiscordID: "123456789012345602"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ProjectReviewerTarget{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetRole, DiscordID: "123456789012345604"}).Error; err != nil {
		t.Fatal(err)
	}
	resolution := kitsu.ProjectTaskTypeSupervisorResolution{
		TaskType: kitsu.TaskType{ID: "task-1"},
		Team: []kitsu.Person{
			{ID: "person-pos", Active: true, Role: "manager", Position: "Supervisor"},
			{ID: "person-role", Active: true, Role: "supervisor", Position: "Lead"},
		},
		Supervisors: []kitsu.Person{{ID: "person-pos"}, {ID: "person-role"}},
	}
	members := []DiscordGuildMember{
		reviewerTestGuildMember("123456789012345601", "", "", ""),
		reviewerTestGuildMember("123456789012345602", "", "", ""),
	}
	installReviewerResolutionReaders(t, resolution, nil, members, nil, []DiscordGuildRole{{ID: "123456789012345604", Name: "Reviewers", Mentionable: true}}, nil)
	got, err := ResolveForumWFAReviewerTargets(db, "https://kitsu.example.test", "kitsu-token", "discord-token", project.KitsuProjectID, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []model.ProjectReviewerTarget{
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetRole, DiscordID: "123456789012345604"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Departmentless Task Type targets=%+v want %+v", got, want)
	}
}

func supervisorFallbackFixture(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Create(&model.UserMap{KitsuID: "person-sup", KitsuName: "Sup", DiscordID: "123456789012345601"}).Error; err != nil {
		t.Fatal(err)
	}
	resolution := kitsu.ProjectTaskTypeSupervisorResolution{
		Team:        []kitsu.Person{{ID: "person-sup", Active: true, Role: "manager", Position: "Supervisor", FirstName: "Sup"}},
		Supervisors: []kitsu.Person{{ID: "person-sup"}},
	}
	members := []DiscordGuildMember{reviewerTestGuildMember("123456789012345601", "", "", "")}
	installReviewerResolutionReaders(t, resolution, nil, members, nil, []DiscordGuildRole{{ID: "123456789012345604", Name: "Reviewers", Mentionable: true}}, nil)
}

func TestResolveForumWFAReviewerTargetsFallsBackToSupervisorsWithoutExplicit(t *testing.T) {
	db, project := reviewerResolutionTestDB(t)
	seedReviewerForumRoute(t, db, project, "task-1")
	supervisorFallbackFixture(t, db)
	got, err := ResolveForumWFAReviewerTargets(db, "https://kitsu.example.test", "kitsu-token", "discord-token", project.KitsuProjectID, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []model.ProjectReviewerTarget{
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetUser, DiscordID: "123456789012345601"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("targets=%+v want=%+v", got, want)
	}
}

func TestResolveForumWFAReviewerTargetsFallsBackToSupervisorsWhenAllExplicitInvalid(t *testing.T) {
	db, project := reviewerResolutionTestDB(t)
	seedReviewerForumRoute(t, db, project, "task-1")
	supervisorFallbackFixture(t, db)
	// A user who is not in the Guild/team, a role the Bot cannot use, and the
	// Guild's @everyone role are all invalid.
	for _, target := range []model.ProjectReviewerTarget{
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetUser, DiscordID: "123456789012345699"},
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetRole, DiscordID: "123456789012345698"},
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetRole, DiscordID: project.DiscordGuildID},
	} {
		if err := db.Create(&target).Error; err != nil {
			t.Fatal(err)
		}
	}
	got, err := ResolveForumWFAReviewerTargets(db, "https://kitsu.example.test", "kitsu-token", "discord-token", project.KitsuProjectID, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []model.ProjectReviewerTarget{
		{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetUser, DiscordID: "123456789012345601"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("targets=%+v want=%+v", got, want)
	}
}

func TestResolveForumWFAReviewerTargetsFailsClosedOnLookupErrors(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		resolutionErr, memberErr, roleErr error
	}{
		{name: "Kitsu", resolutionErr: errors.New("Kitsu unavailable")},
		{name: "Guild members", memberErr: errors.New("Discord members unavailable")},
		{name: "Guild roles", roleErr: errors.New("Discord roles unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, project := reviewerResolutionTestDB(t)
			seedReviewerForumRoute(t, db, project, "task-1")
			if err := db.Create(&model.ProjectReviewerTarget{ProjectID: project.ID, TaskTypeID: "task-1", TargetKind: model.ReviewerTargetRole, DiscordID: "123456789012345604"}).Error; err != nil {
				t.Fatal(err)
			}
			installReviewerResolutionReaders(t, kitsu.ProjectTaskTypeSupervisorResolution{}, tc.resolutionErr, nil, tc.memberErr, []DiscordGuildRole{{ID: "123456789012345604", Name: "Reviewers", Mentionable: true}}, tc.roleErr)
			got, err := ResolveForumWFAReviewerTargets(db, "https://kitsu.example.test", "kitsu-token", "discord-token", project.KitsuProjectID, "task-1")
			if err == nil || len(got) != 0 {
				t.Fatalf("lookup error did not fail closed: targets=%+v err=%v", got, err)
			}
		})
	}
}

// Defect (owner-reported 2026-12-20): the tier-3 WFA fallback names only Guild
// administrators who are also linked in the global User Linking and on the
// Production's live team. An unlinked administrator is never mentioned, however
// many administrator permissions they hold.
func TestProductionTeamGuildAdministratorsRequiresLinkedTeamAdministrator(t *testing.T) {
	db, project := reviewerResolutionTestDB(t)
	linkedAdmin := "123456789012345601"
	unlinkedAdmin := "123456789012345602"
	offTeamAdmin := "123456789012345603"
	teamNonAdmin := "123456789012345604"
	adminRole := "123456789012345701"
	memberRole := "123456789012345702"

	for _, user := range []model.UserMap{
		{KitsuID: "person-linked-admin", KitsuName: "Linked Admin", DiscordID: linkedAdmin},
		{KitsuID: "person-off-team", KitsuName: "Off Team Admin", DiscordID: offTeamAdmin},
		{KitsuID: "person-team-non-admin", KitsuName: "Team Non Admin", DiscordID: teamNonAdmin},
	} {
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
	}
	membersBody := `[
		{"user":{"id":"` + linkedAdmin + `"},"roles":["` + adminRole + `"]},
		{"user":{"id":"` + unlinkedAdmin + `"},"roles":["` + adminRole + `"]},
		{"user":{"id":"` + offTeamAdmin + `"},"roles":["` + adminRole + `"]},
		{"user":{"id":"` + teamNonAdmin + `"},"roles":["` + memberRole + `"]}
	]`
	rolesBody := `[{"id":"` + adminRole + `","permissions":"8"},{"id":"` + memberRole + `","permissions":"1024"}]`
	warmGuildDirectoryCache(t, project.DiscordGuildID, membersBody, rolesBody)
	team := []kitsu.Person{{ID: "person-linked-admin", Active: true}, {ID: "person-team-non-admin", Active: true}}
	oldTeam := reviewerProductionTeamReader
	reviewerProductionTeamReader = func(*gorm.DB, string) ([]kitsu.Person, error) { return team, nil }
	t.Cleanup(func() { reviewerProductionTeamReader = oldTeam })

	got := ProductionTeamGuildAdministrators(db, project.KitsuProjectID, project.DiscordGuildID, "synthetic-token")
	if len(got) != 1 || got[0] != linkedAdmin {
		t.Fatalf("admins = %v, want only the linked team administrator %s (unlinked and off-team administrators must fall off)", got, linkedAdmin)
	}
}

// An administrator nobody links and a team nobody administrates both leave the
// fallback empty, which the WFA signal then posts without mentions.
func TestProductionTeamGuildAdministratorsLeavesUnresolvedSignalsRecipientless(t *testing.T) {
	adminRole := "123456789012345701"
	unlinkedAdmin := "123456789012345602"
	membersBody := `[{"user":{"id":"` + unlinkedAdmin + `"},"roles":["` + adminRole + `"]}]`
	rolesBody := `[{"id":"` + adminRole + `","permissions":"8"}]`

	for _, tc := range []struct {
		name    string
		team    []kitsu.Person
		teamErr error
	}{
		{name: "only an unlinked administrator", team: []kitsu.Person{{ID: "person-linked", Active: true}}},
		{name: "the team cannot be read", teamErr: errors.New("Kitsu unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, project := reviewerResolutionTestDB(t)
			if err := db.Create(&model.UserMap{KitsuID: "person-linked", KitsuName: "Linked", DiscordID: "123456789012345699"}).Error; err != nil {
				t.Fatal(err)
			}
			warmGuildDirectoryCache(t, project.DiscordGuildID, membersBody, rolesBody)
			oldTeam := reviewerProductionTeamReader
			reviewerProductionTeamReader = func(*gorm.DB, string) ([]kitsu.Person, error) { return tc.team, tc.teamErr }
			t.Cleanup(func() { reviewerProductionTeamReader = oldTeam })

			if got := ProductionTeamGuildAdministrators(db, project.KitsuProjectID, project.DiscordGuildID, "synthetic-token"); len(got) != 0 {
				t.Fatalf("admins = %v, want none so the signal posts without mentions", got)
			}
		})
	}
}
