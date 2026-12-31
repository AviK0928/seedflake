package com.example;

import static org.junit.jupiter.api.Assertions.assertEquals;

import org.junit.jupiter.api.Disabled;
import org.junit.jupiter.api.Nested;
import org.junit.jupiter.api.Test;

class OutcomesTest {

    @Test
    void passes() {
    }

    @Test
    void fails() {
        System.out.println("printed by the test");
        assertEquals(3, 1 + 1);
    }

    @Test
    void throwsAnException() {
        throw new IllegalStateException("cannot connect");
    }

    @Test
    @Disabled("not today")
    void skipped() {
    }

    @Nested
    class Inner {
        @Test
        void failsInside() {
            assertEquals("a", "b");
        }
    }
}