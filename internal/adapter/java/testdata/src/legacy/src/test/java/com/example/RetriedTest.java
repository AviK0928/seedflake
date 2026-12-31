package com.example;

import static org.junit.Assert.assertTrue;

import org.junit.Test;

public class RetriedTest {

    private static int attempts = 0;

    // Fails once and then passes. Surefire calls that flaky and reports a pass.
    @Test
    public void passesTheSecondTime() {
        attempts++;
        assertTrue("attempt " + attempts, attempts > 1);
    }
}