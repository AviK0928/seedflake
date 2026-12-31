package com.example.users;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotEquals;
import static org.junit.jupiter.api.Assertions.fail;

import org.junit.jupiter.api.Disabled;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;

class UsersTest {

    // The seed that seedflake gave JUnit, or 1 in a plain "mvn test". Reading it
    // makes the flaky tests here repeatable: the same seed always gives the same
    // result.
    private static final long SEED = Long.getLong("junit.jupiter.execution.order.random.seed", 1);

    // Stable: always passes.
    @ParameterizedTest
    @CsvSource({"10, false", "18, true", "40, true"})
    void isAdult(int age, boolean want) {
        assertEquals(want, Users.isAdult(age));
    }

    // Stable, but it leaves a user behind in the shared registry.
    @Test
    void register() {
        int before = Users.count();
        Users.register("ana");
        assertEquals(before + 1, Users.count());
    }

    // Flaky because of order: fails whenever register runs before it.
    @Test
    void registryStartsEmpty() {
        assertEquals(0, Users.count());
    }

    // Flaky: fails for one seed in four, whatever the order.
    @Test
    void sometimesSlow() {
        assertNotEquals(0, SEED % 4, "simulated timeout: seed is divisible by 4");
    }

    // Failing: never passes.
    @Test
    void alwaysFails() {
        fail("this test fails on purpose");
    }

    // Skipped: never runs.
    @Test
    @Disabled("needs a network")
    void needsNetwork() {
    }
}