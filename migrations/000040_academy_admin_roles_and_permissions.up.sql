BEGIN;

INSERT INTO auth.roles (id, role_key, name, description, system, created_at, updated_at)
VALUES
    (
        '36000000-0000-4000-8000-000000000006'::uuid,
        'platform.admin',
        'Platform administrator',
        'Administers the Kybern platform and Academy operations.',
        TRUE,
        NOW(),
        NOW()
    ),
    (
        '37000000-0000-4000-8000-000000000007'::uuid,
        'academy.instructor',
        'Academy instructor',
        'Teaches and grades assigned Academy courses.',
        TRUE,
        NOW(),
        NOW()
    )
ON CONFLICT (role_key) DO NOTHING;

INSERT INTO auth.permissions (id, permission_key, name, description, created_at, updated_at)
VALUES
    (
        '3b600000-0000-4000-8000-00000000000b'::uuid,
        'identity.admin.invite',
        'Invite administrators',
        'Issues and manages invitations for platform administrators.',
        NOW(),
        NOW()
    ),
    (
        '3b700000-0000-4000-8000-00000000000b'::uuid,
        'academy.instructor.invite',
        'Invite instructors',
        'Issues and manages invitations for Academy instructors.',
        NOW(),
        NOW()
    ),
    (
        '38000000-0000-4000-8000-000000000008'::uuid,
        'academy.cohort.administer',
        'Administer cohorts',
        'Controls Academy cohort lifecycle and configuration.',
        NOW(),
        NOW()
    ),
    (
        '39000000-0000-4000-8000-000000000009'::uuid,
        'academy.course.administer',
        'Administer courses',
        'Controls Academy courses, curriculum approvals, and instructor assignments.',
        NOW(),
        NOW()
    ),
    (
        '76000000-0000-4000-8000-000000000006'::uuid,
        'academy.enrollment.administer',
        'Administer enrollments',
        'Reviews applications and manages learner enrollment states.',
        NOW(),
        NOW()
    ),
    (
        '3a000000-0000-4000-8000-00000000000a'::uuid,
        'academy.curriculum.manage',
        'Manage curriculum',
        'Creates and edits curriculum content for assigned courses.',
        NOW(),
        NOW()
    ),
    (
        '3b000000-0000-4000-8000-00000000000b'::uuid,
        'academy.curriculum.review',
        'Review curriculum',
        'Reviews and approves submitted course curriculum modules.',
        NOW(),
        NOW()
    ),
    (
        '3b100000-0000-4000-8000-00000000000b'::uuid,
        'academy.session.manage',
        'Manage class sessions',
        'Schedules and manages class sessions and attendance.',
        NOW(),
        NOW()
    ),
    (
        '3b200000-0000-4000-8000-00000000000b'::uuid,
        'academy.assignment.manage',
        'Manage assignments',
        'Creates and manages assignments, rubrics, and grading.',
        NOW(),
        NOW()
    ),
    (
        '3b300000-0000-4000-8000-00000000000b'::uuid,
        'academy.lab.manage',
        'Manage Break-It Labs',
        'Creates, manages, and reviews Break-It Labs.',
        NOW(),
        NOW()
    ),
    (
        '3b400000-0000-4000-8000-00000000000b'::uuid,
        'academy.discussion.moderate',
        'Moderate discussions',
        'Moderates course discussions and comments.',
        NOW(),
        NOW()
    )
ON CONFLICT (permission_key) DO NOTHING;

-- Grant permissions to platform.admin
INSERT INTO auth.role_permissions (role_id, permission_id, granted_at)
SELECT r.id, p.id, NOW()
FROM auth.roles r
CROSS JOIN auth.permissions p
WHERE r.role_key = 'platform.admin'
  AND p.permission_key IN (
      'identity.admin.invite',
      'academy.instructor.invite',
      'academy.cohort.administer',
      'academy.course.administer',
      'academy.enrollment.administer',
      'academy.curriculum.manage',
      'academy.curriculum.review',
      'academy.session.manage',
      'academy.assignment.manage',
      'academy.lab.manage',
      'academy.discussion.moderate'
  )
ON CONFLICT (role_id, permission_id) DO NOTHING;

-- Grant permissions to academy.instructor
INSERT INTO auth.role_permissions (role_id, permission_id, granted_at)
SELECT r.id, p.id, NOW()
FROM auth.roles r
CROSS JOIN auth.permissions p
WHERE r.role_key = 'academy.instructor'
  AND p.permission_key IN (
      'academy.curriculum.manage',
      'academy.session.manage',
      'academy.assignment.manage',
      'academy.lab.manage',
      'academy.discussion.moderate'
  )
ON CONFLICT (role_id, permission_id) DO NOTHING;

COMMIT;
