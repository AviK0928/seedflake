package com.example.users;

import java.util.ArrayList;
import java.util.List;

/** A tiny class whose tests are flaky on purpose. */
public final class Users {

    // Static, so every test in the same JVM shares it. That is what makes one of
    // the tests depend on the order it runs in.
    private static final List<String> REGISTRY = new ArrayList<>();

    private Users() {
    }

    /** Adds a user. */
    public static void register(String name) {
        REGISTRY.add(name);
    }

    /** Returns how many users are registered. */
    public static int count() {
        return REGISTRY.size();
    }

    /** Returns whether someone of the given age is an adult. */
    public static boolean isAdult(int age) {
        return age >= 18;
    }
}